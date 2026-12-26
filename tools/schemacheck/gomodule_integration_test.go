//go:build integration

package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

const consumerSource = `package main

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	schemacatalogue "MODULE/ergaleia/schemacatalogue/v1"
	"MODULE/ergaleia/third_party/antigravity"
)

func main() {
	revisions := antigravity.Revisions()
	fmt.Printf("revisions=%s\n", strings.Join(revisions, ","))

	_, err := antigravity.Files("no_such_revision")
	fmt.Printf("unknown=%v\n", err)

	first, err := antigravity.Files(revisions[0])
	if err != nil {
		fmt.Printf("files %s: %v\n", revisions[0], err)
		return
	}
	second, err := antigravity.Files(revisions[0])
	if err != nil {
		fmt.Printf("files %s: %v\n", revisions[0], err)
		return
	}
	fmt.Printf("distinct=%v\n", first != second)

	catalogue, err := schemacatalogue.Load()
	if err != nil {
		fmt.Printf("load: %v\n", err)
		return
	}
	fmt.Printf("entries=%d\n", len(catalogue.GetEntries()))
	for _, e := range catalogue.GetEntries() {
		files, err := antigravity.Files(e.GetSchemaRevision())
		if err != nil {
			fmt.Printf("entry %s %s: %v\n", e.GetVendor(), e.GetAppVersion(), err)
			continue
		}
		for _, name := range []string{e.GetStepMessage(), e.GetMetadataMessage()} {
			kind := "missing"
			if d, err := files.FindDescriptorByName(protoreflect.FullName(name)); err == nil {
				kind = "other"
				if _, ok := d.(protoreflect.MessageDescriptor); ok {
					kind = "message"
				}
			}
			_, globalErr := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
			fmt.Printf("entry %s %s %s %s global=%v\n", e.GetVendor(), e.GetAppVersion(), name, kind, globalErr == nil)
		}
	}
}
`

func runIn(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s (in %s): %v\nstdout:\n%s\nstderr:\n%s", name, strings.Join(args, " "), dir, err, stdout.String(), stderr.String())
	}
	return stdout.String()
}

func hasUnknown(m protoreflect.Message) bool {
	if len(m.GetUnknown()) > 0 {
		return true
	}
	found := false
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList() && fd.Message() != nil:
			l := v.List()
			for i := range l.Len() {
				found = found || hasUnknown(l.Get(i).Message())
			}
		case !fd.IsList() && !fd.IsMap() && fd.Message() != nil:
			found = hasUnknown(v.Message())
		}
		return !found
	})
	return found
}

func submatches(re *regexp.Regexp, text string) []string {
	var values []string
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		values = append(values, m[1])
	}
	return values
}

func TestAssembledModuleOfTheRepository(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	image := filepath.Join(work, "head.binpb")
	runIn(t, root, "buf", "build", "-o", image)

	catalogueText, err := os.ReadFile(filepath.Join(root, "catalogue", "catalogue.txtpb"))
	if err != nil {
		t.Fatal(err)
	}
	var wantRevisions []string
	entries, err := os.ReadDir(filepath.Join(root, "proto", "ergaleia", "third_party", "antigravity"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			wantRevisions = append(wantRevisions, e.Name())
		}
	}
	slices.Sort(wantRevisions)
	vendors := submatches(regexp.MustCompile(`(?m)^\s*vendor: "([^"]*)"`), string(catalogueText))
	appVersions := submatches(regexp.MustCompile(`(?m)^\s*app_version: "([^"]*)"`), string(catalogueText))
	steps := submatches(regexp.MustCompile(`(?m)^\s*step_message: "([^"]*)"`), string(catalogueText))
	metadatas := submatches(regexp.MustCompile(`(?m)^\s*metadata_message: "([^"]*)"`), string(catalogueText))
	if len(vendors) == 0 || len(vendors) != len(appVersions) || len(vendors) != len(steps) || len(vendors) != len(metadatas) {
		t.Fatalf("the catalogue's entries could not be read: %d vendors, %d versions, %d steps, %d metadata messages",
			len(vendors), len(appVersions), len(steps), len(metadatas))
	}

	toolMod, err := modfile.Parse("go.mod", toolGoMod, nil)
	if err != nil {
		t.Fatal(err)
	}
	toolSum, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	var protobufVersion string
	for _, r := range toolMod.Require {
		if r.Mod.Path == "google.golang.org/protobuf" {
			protobufVersion = r.Mod.Version
		}
	}

	for _, tt := range []struct{ version, module string }{
		{"v0.4.0", moduleBase},
		{"v2.0.0", moduleBase + "/v2"},
	} {
		t.Run(tt.version, func(t *testing.T) {
			dir := filepath.Join(work, tt.version)
			generated := filepath.Join(dir, "generated")
			module := filepath.Join(dir, "module")

			template := execute("go-template", "--template", filepath.Join(root, "buf.gen.go.yaml"), "--version", tt.version, "--out", generated)
			requireCode(t, template, 0)
			templatePath := writeFile(t, dir, "buf.gen.yaml", []byte(template.stdout))
			runIn(t, root, "buf", "generate", "--template", templatePath)
			requireCode(t, execute(
				"assemble-go", "--version", tt.version, "--generated", generated, "--image", image,
				"--catalogue", filepath.Join(root, "catalogue", "catalogue.txtpb"), "--sources", filepath.Join(root, "release", "go"),
				"--out", module,
			), 0)

			var goFiles, antigravityGo []string
			err := filepath.WalkDir(module, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
					return err
				}
				rel, err := filepath.Rel(module, path)
				goFiles = append(goFiles, filepath.ToSlash(rel))
				if strings.HasPrefix(filepath.ToSlash(rel), "ergaleia/third_party/antigravity/") {
					antigravityGo = append(antigravityGo, filepath.ToSlash(rel))
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(goFiles, func(f string) bool { return strings.HasSuffix(f, ".pb.go") }) {
				t.Errorf("the module holds no generated Go: %v", goFiles)
			}
			if !slices.Equal(antigravityGo, []string{"ergaleia/third_party/antigravity/revisions.go"}) {
				t.Errorf("Go under the Antigravity directory = %v, want only revisions.go", antigravityGo)
			}

			revisionFiles, err := filepath.Glob(filepath.Join(module, "ergaleia", "third_party", "antigravity", "revisions", "*.binpb"))
			if err != nil || len(revisionFiles) != len(wantRevisions) {
				t.Fatalf("revision files = %v (%v), want one per revision directory %v", revisionFiles, err, wantRevisions)
			}
			for _, file := range revisionFiles {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				var set descriptorpb.FileDescriptorSet
				if err := proto.Unmarshal(data, &set); err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				for _, f := range set.GetFile() {
					if f.GetSourceCodeInfo() != nil || hasUnknown(f.ProtoReflect()) {
						t.Errorf("%s: %s keeps source info or an unknown field", filepath.Base(file), f.GetName())
					}
				}
			}

			consumer := filepath.Join(dir, "consumer")
			writeFile(t, consumer, "go.mod", []byte(fmt.Sprintf(
				"module consumer\n\ngo %s\n\nrequire (\n\t%s %s\n\tgoogle.golang.org/protobuf %s\n)\n\nreplace %s => %s\n",
				toolMod.Go.Version, tt.module, tt.version, protobufVersion, tt.module, module,
			)))
			writeFile(t, consumer, "go.sum", toolSum)
			writeFile(t, module, "go.sum", toolSum)
			writeFile(t, consumer, "main.go", []byte(strings.ReplaceAll(consumerSource, "MODULE", tt.module)))

			runIn(t, module, "go", "build", "./...")
			runIn(t, module, "go", "vet", "./...")
			got := runIn(t, consumer, "go", "run", ".")

			want := fmt.Sprintf("revisions=%s\nunknown=unknown Antigravity schema revision \"no_such_revision\"\ndistinct=true\nentries=%d\n",
				strings.Join(wantRevisions, ","), len(vendors))
			for i := range vendors {
				for _, name := range []string{steps[i], metadatas[i]} {
					want += fmt.Sprintf("entry %s %s %s message global=false\n", vendors[i], appVersions[i], name)
				}
			}
			if got != want {
				t.Errorf("the consumer printed\n%s\nwant\n%s", got, want)
			}
		})
	}
}
