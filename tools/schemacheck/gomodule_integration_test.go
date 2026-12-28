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
)

const consumerSource = `package main

import (
	"fmt"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	schemacatalogue "MODULE/ergaleia/schemacatalogue/v1"
	cortex "MODULE/ergaleia/third_party/antigravity/v1_6_4/third_party/jetski/cortex_pb"
	coder "MODULE/ergaleia/third_party/antigravity/v1_6_4/third_party/gemini_coder/proto"
)

func main() {
	catalogue, err := schemacatalogue.Load()
	if err != nil {
		fmt.Printf("load: %v\n", err)
		return
	}
	fmt.Printf("entries=%d\n", len(catalogue.GetEntries()))
	for _, e := range catalogue.GetEntries() {
		fmt.Printf("entry %s %s later_versions=%v step=%s metadata=%s\n",
			e.GetVendor(), e.GetAppVersion(), e.GetLaterVersions(), e.GetStepMessage(), e.GetMetadataMessage())
	}

	for _, m := range []struct {
		role string
		name protoreflect.FullName
	}{
		{"step", (&coder.Step{}).ProtoReflect().Descriptor().FullName()},
		{"metadata", (&cortex.CortexTrajectoryMetadata{}).ProtoReflect().Descriptor().FullName()},
	} {
		_, err := protoregistry.GlobalFiles.FindDescriptorByName(m.name)
		fmt.Printf("typed %s=%s registered=%v\n", m.role, m.name, err == nil)
	}
}
`

type catalogueEntry struct {
	vendor, appVersion, step, metadata string
	laterVersions                      bool
}

func readEntries(text string) []catalogueEntry {
	laterVersions := regexp.MustCompile(`(?m)^\s*later_versions: true\s*$`)
	var entries []catalogueEntry
	for _, block := range strings.Split(text, "entries {")[1:] {
		field := func(name string) string {
			m := regexp.MustCompile(`(?m)^\s*` + name + `: "([^"]*)"`).FindStringSubmatch(block)
			if m == nil {
				return ""
			}
			return m[1]
		}
		entries = append(entries, catalogueEntry{
			vendor:        field("vendor"),
			appVersion:    field("app_version"),
			step:          field("step_message"),
			metadata:      field("metadata_message"),
			laterVersions: laterVersions.MatchString(block),
		})
	}
	return entries
}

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
	catalogueEntries := readEntries(string(catalogueText))
	wantLater := map[string]bool{"antigravity": false, "claude": true, "codex": true}
	if len(catalogueEntries) != len(wantLater) {
		t.Fatalf("the catalogue holds %d entries, want one for each of %v", len(catalogueEntries), wantLater)
	}
	var antigravityEntry catalogueEntry
	for _, e := range catalogueEntries {
		later, known := wantLater[e.vendor]
		if !known || e.laterVersions != later {
			t.Fatalf("entry %+v: want a vendor of %v with later_versions as listed", e, wantLater)
		}
		if e.vendor == "antigravity" {
			antigravityEntry = e
		}
	}
	if antigravityEntry.step == "" || antigravityEntry.metadata == "" {
		t.Fatalf("the Antigravity entry %+v names no step_message or metadata_message", antigravityEntry)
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
				"--catalogue", filepath.Join(root, "catalogue", "catalogue.txtpb"), "--sources", filepath.Join(root, "release", "_go"),
				"--out", module,
			), 0)

			var goFiles, binpbFiles []string
			generatedRevisions := map[string]bool{}
			err := filepath.WalkDir(module, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, err := filepath.Rel(module, path)
				if err != nil {
					return err
				}
				rel = filepath.ToSlash(rel)
				if strings.HasSuffix(rel, ".binpb") {
					binpbFiles = append(binpbFiles, rel)
				}
				if !strings.HasSuffix(rel, ".go") {
					return nil
				}
				goFiles = append(goFiles, rel)
				if revision, ok := strings.CutPrefix(rel, "ergaleia/third_party/antigravity/"); ok && strings.HasSuffix(rel, ".pb.go") {
					generatedRevisions[strings.SplitN(revision, "/", 2)[0]] = true
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(goFiles, func(f string) bool { return strings.HasSuffix(f, ".pb.go") }) {
				t.Errorf("the module holds no generated Go: %v", goFiles)
			}
			for _, revision := range wantRevisions {
				if !generatedRevisions[revision] {
					t.Errorf("the module holds no generated Go for Antigravity revision %s: %v", revision, goFiles)
				}
			}
			if slices.Contains(goFiles, "ergaleia/third_party/antigravity/revisions.go") {
				t.Error("the module still holds the descriptor-set API ergaleia/third_party/antigravity/revisions.go")
			}
			if len(binpbFiles) != 0 {
				t.Errorf("the module holds descriptor sets %v, want none", binpbFiles)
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

			want := fmt.Sprintf("entries=%d\n", len(catalogueEntries))
			for _, e := range catalogueEntries {
				want += fmt.Sprintf("entry %s %s later_versions=%v step=%s metadata=%s\n", e.vendor, e.appVersion, e.laterVersions, e.step, e.metadata)
			}
			want += fmt.Sprintf("typed step=%s registered=true\ntyped metadata=%s registered=true\n", antigravityEntry.step, antigravityEntry.metadata)
			if got != want {
				t.Errorf("the consumer printed\n%s\nwant\n%s", got, want)
			}
		})
	}
}
