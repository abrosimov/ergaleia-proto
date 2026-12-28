package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

const (
	revisionDir = "ergaleia/third_party/antigravity/v1_6_4"
	goodSHA     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

const validCatalogue = `entries {
  vendor: "antigravity"
  app_version: "1.6.4"
  schema_revision: "v1_6_4"
  step_message: "antigravity.v1_6_4.Step"
  metadata_message: "antigravity.v1_6_4.Metadata"
  source_sha256: "` + goodSHA + `"
}
`

var versionLine = regexp.MustCompile(`(?m)^v[0-9]+\.[0-9]+\.[0-9]+$`)

type result struct {
	code   int
	stdout string
	stderr string
}

func execute(args ...string) result {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func stringField(name string, number int32) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(name),
		Number: proto.Int32(number),
		Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
	}
}

func boolField(name string, number int32) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:   proto.String(name),
		Number: proto.Int32(number),
		Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:   descriptorpb.FieldDescriptorProto_TYPE_BOOL.Enum(),
	}
}

func catalogueProto() *descriptorpb.FileDescriptorProto {
	return &descriptorpb.FileDescriptorProto{
		Name:    proto.String("ergaleia/schemacatalogue/v1/catalogue.proto"),
		Package: proto.String("ergaleia.schemacatalogue.v1"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: proto.String("Catalogue"),
				Field: []*descriptorpb.FieldDescriptorProto{{
					Name:     proto.String("entries"),
					Number:   proto.Int32(1),
					Label:    descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
					Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
					TypeName: proto.String(".ergaleia.schemacatalogue.v1.Entry"),
				}},
			},
			{
				Name: proto.String("Entry"),
				Field: []*descriptorpb.FieldDescriptorProto{
					stringField("vendor", 1),
					stringField("app_version", 2),
					stringField("schema_revision", 3),
					stringField("step_message", 4),
					stringField("metadata_message", 5),
					stringField("source_sha256", 6),
					boolField("later_versions", 7),
				},
			},
		},
	}
}

func vendorProto(extraFields ...string) *descriptorpb.FileDescriptorProto {
	step := &descriptorpb.DescriptorProto{Name: proto.String("Step"), Field: []*descriptorpb.FieldDescriptorProto{stringField("id", 1)}}
	for i, name := range extraFields {
		step.Field = append(step.Field, stringField(name, int32(i+2)))
	}
	return &descriptorpb.FileDescriptorProto{
		Name:    proto.String(revisionDir + "/step.proto"),
		Package: proto.String("antigravity.v1_6_4"),
		Syntax:  proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			step,
			{Name: proto.String("Metadata"), Field: []*descriptorpb.FieldDescriptorProto{stringField("id", 1)}},
		},
	}
}

func imageBytes(t *testing.T, files ...*descriptorpb.FileDescriptorProto) []byte {
	t.Helper()
	data, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: files})
	if err != nil {
		t.Fatalf("marshalling an image: %v", err)
	}
	return data
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return full
}

func writeTree(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		writeFile(t, root, name, []byte(content))
	}
	return root
}

func requireCode(t *testing.T, got result, want int) {
	t.Helper()
	if got.code != want {
		t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", got.code, want, got.stdout, got.stderr)
	}
}

func requireProblemsOnStderr(t *testing.T, got result, want string) {
	t.Helper()
	if got.stdout != "" {
		t.Errorf("stdout = %q, want it empty: stdout carries data only", got.stdout)
	}
	if got.stderr != want {
		t.Errorf("stderr = %q, want %q", got.stderr, want)
	}
}

func TestRunDispatch(t *testing.T) {
	t.Run("no arguments", func(t *testing.T) {
		got := execute()
		requireCode(t, got, 2)
		if !strings.Contains(got.stderr, "usage:") || got.stdout != "" {
			t.Errorf("stdout = %q, stderr = %q, want usage on stderr only", got.stdout, got.stderr)
		}
	})

	t.Run("an unknown subcommand", func(t *testing.T) {
		got := execute("frobnicate")
		requireCode(t, got, 2)
		if !strings.Contains(got.stderr, `unknown subcommand "frobnicate"`) || got.stdout != "" {
			t.Errorf("stdout = %q, stderr = %q", got.stdout, got.stderr)
		}
	})

	for _, arg := range []string{"-h", "-help", "--help", "help"} {
		t.Run("help via "+arg, func(t *testing.T) {
			got := execute(arg)
			requireCode(t, got, 0)
			if !strings.Contains(got.stdout, "usage:") || got.stderr != "" {
				t.Errorf("stdout = %q, stderr = %q, want usage on stdout only", got.stdout, got.stderr)
			}
		})
	}

	for _, sub := range []string{"catalogue", "frozen", "release-version", "go-template", "assemble-go"} {
		t.Run(sub+" -h", func(t *testing.T) {
			requireCode(t, execute(sub, "-h"), 0)
		})
		t.Run(sub+" with an unknown flag", func(t *testing.T) {
			requireCode(t, execute(sub, "--no-such-flag"), 2)
		})
		t.Run(sub+" with a positional argument", func(t *testing.T) {
			got := execute(sub, "stray")
			requireCode(t, got, 2)
		})
	}

	t.Run("a positional argument is named", func(t *testing.T) {
		got := execute("catalogue", "--image", "a", "--catalogue", "b", "--proto-root", "c", "stray")
		requireCode(t, got, 2)
		if !strings.Contains(got.stderr, `unexpected argument "stray"`) {
			t.Errorf("stderr = %q", got.stderr)
		}
	})
}

func TestRunRequiredFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
		not  []string
	}{
		{"catalogue names all three", []string{"catalogue"}, []string{"--image is required", "--catalogue is required", "--proto-root is required"}, nil},
		{"catalogue names only the missing one", []string{"catalogue", "--image", "x", "--catalogue", "y"}, []string{"--proto-root is required"}, []string{"--image is required", "--catalogue is required"}},
		{"frozen names all four", []string{"frozen"}, []string{"--base is required", "--base-catalogue is required", "--head is required", "--head-catalogue is required"}, nil},
		{"frozen needs the head catalogue even when the base is absent", []string{"frozen", "--base", "x", "--base-catalogue", "y", "--head", "z"}, []string{"--head-catalogue is required"}, nil},
		{"release-version needs the version major", []string{"release-version"}, []string{"--version-major is required"}, []string{"--base-image is required"}},
		{
			"release-version with a tag names the four snapshot flags",
			[]string{"release-version", "--version-major", "V", "--last-tag", "v0.1.0"},
			[]string{"--base-image is required", "--base-catalogue is required", "--head-image is required", "--head-catalogue is required"}, nil,
		},
		{
			"release-version with a tag names only what is missing",
			[]string{"release-version", "--version-major", "V", "--last-tag", "v0.1.0", "--base-image", "a", "--head-image", "b"},
			[]string{"--base-catalogue is required", "--head-catalogue is required"}, []string{"--base-image is required", "--head-image is required"},
		},
		{"go-template names all three", []string{"go-template"}, []string{"--template is required", "--version is required", "--out is required"}, nil},
		{
			"go-template names only the missing one",
			[]string{"go-template", "--template", "t", "--out", "o"},
			[]string{"--version is required"}, []string{"--template is required", "--out is required"},
		},
		{
			"assemble-go names all six",
			[]string{"assemble-go"},
			[]string{"--version is required", "--generated is required", "--image is required", "--catalogue is required", "--sources is required", "--out is required"}, nil,
		},
		{
			"assemble-go names only the missing ones",
			[]string{"assemble-go", "--version", "v0.1.0", "--generated", "g", "--image", "i", "--catalogue", "c"},
			[]string{"--sources is required", "--out is required"}, []string{"--version is required", "--generated is required", "--image is required", "--catalogue is required"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := execute(tt.args...)
			requireCode(t, got, 2)
			if got.stdout != "" {
				t.Errorf("stdout = %q, want empty", got.stdout)
			}
			for _, w := range tt.want {
				if !strings.Contains(got.stderr, w) {
					t.Errorf("stderr lacks %q:\n%s", w, got.stderr)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(got.stderr, n) {
					t.Errorf("stderr mentions %q, want it absent:\n%s", n, got.stderr)
				}
			}
		})
	}
}

type catalogueFixture struct {
	image, catalogue, protoRoot string
}

func newCatalogueFixture(t *testing.T) catalogueFixture {
	t.Helper()
	dir := t.TempDir()
	return catalogueFixture{
		image:     writeFile(t, dir, "image.binpb", imageBytes(t, catalogueProto(), vendorProto())),
		catalogue: writeFile(t, dir, "catalogue.txtpb", []byte(validCatalogue)),
		protoRoot: writeTree(t, filepath.Join(dir, "proto"), map[string]string{revisionDir + "/step.proto": "x"}),
	}
}

func (f catalogueFixture) args() []string {
	return []string{"catalogue", "--image", f.image, "--catalogue", f.catalogue, "--proto-root", f.protoRoot}
}

func TestRunCatalogue(t *testing.T) {
	t.Run("a valid catalogue prints nothing", func(t *testing.T) {
		got := execute(newCatalogueFixture(t).args()...)
		requireCode(t, got, 0)
		if got.stdout != "" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want both empty", got.stdout, got.stderr)
		}
	})

	t.Run("a problem is printed on stderr with exit 1 and nothing on stdout", func(t *testing.T) {
		f := newCatalogueFixture(t)
		writeFile(t, filepath.Dir(f.catalogue), "catalogue.txtpb", []byte(strings.Replace(validCatalogue, goodSHA, "short", 1)))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.catalogue+": entry 1 (vendor \"antigravity\", app_version \"1.6.4\"): source_sha256 \"short\" is not 64 lowercase hexadecimal characters\n")
	})

	t.Run("every unreadable input is reported", func(t *testing.T) {
		dir := t.TempDir()
		missing := func(name string) string { return filepath.Join(dir, name) }

		got := execute("catalogue", "--image", missing("no.binpb"), "--catalogue", missing("no.txtpb"), "--proto-root", missing("no-proto"))

		requireCode(t, got, 1)
		want := missing("no.binpb") + ": cannot read: no such file or directory\n" +
			missing("no.txtpb") + ": cannot read: no such file or directory\n" +
			missing("no-proto") + ": cannot read: no such file or directory\n"
		requireProblemsOnStderr(t, got, want)
	})

	t.Run("a proto root that is a file", func(t *testing.T) {
		f := newCatalogueFixture(t)
		f.protoRoot = writeFile(t, t.TempDir(), "root", []byte("x"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.protoRoot+": is not a directory\n")
	})

	t.Run("an image that is not a protobuf", func(t *testing.T) {
		f := newCatalogueFixture(t)
		writeFile(t, filepath.Dir(f.image), "image.binpb", []byte{0xff, 0xff, 0xff})

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if got.stdout != "" || !strings.HasPrefix(got.stderr, f.image+": ") || strings.Count(got.stderr, "\n") != 1 {
			t.Errorf("stdout = %q, stderr = %q, want nothing on stdout and one line naming the image on stderr", got.stdout, got.stderr)
		}
	})

	t.Run("a missing revision directory is found through the real file system", func(t *testing.T) {
		f := newCatalogueFixture(t)
		f.protoRoot = writeTree(t, filepath.Join(t.TempDir(), "proto"), map[string]string{"ergaleia/transcript/v1/transcript.proto": "x"})

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if got.stdout != "" || !strings.Contains(got.stderr, "revision directory "+f.protoRoot+"/"+revisionDir+" does not exist") {
			t.Errorf("stdout = %q, stderr = %q, want the problem on stderr only", got.stdout, got.stderr)
		}
	})

	t.Run("a revision directory with no entry is found through the real file system", func(t *testing.T) {
		f := newCatalogueFixture(t)
		writeFile(t, f.protoRoot, "ergaleia/third_party/antigravity/v2/step.proto", []byte("x"))
		writeFile(t, f.protoRoot, "ergaleia/third_party/gemini/NOTES.md", []byte("x"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		want := f.protoRoot + "/ergaleia/third_party/antigravity/v2: revision directory has no entry in " + f.catalogue + "\n" +
			f.protoRoot + "/ergaleia/third_party/gemini: vendor directory has no revision directory and no entry in " + f.catalogue + "\n"
		requireProblemsOnStderr(t, got, want)
		if got.stdout != "" {
			t.Errorf("stdout = %q, want empty", got.stdout)
		}
	})

	t.Run("a later_versions entry whose revision has no record message is refused", func(t *testing.T) {
		f := newCatalogueFixture(t)
		writeFile(t, filepath.Dir(f.catalogue), "catalogue.txtpb", []byte(validCatalogue+"entries {\n  vendor: \"claude\"\n  app_version: \"2.1.132\"\n  schema_revision: \"v1\"\n  later_versions: true\n}\n"))
		writeFile(t, f.protoRoot, "ergaleia/third_party/claude/v1/session_log.proto", []byte("x"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if want := "later_versions needs a revision of JSON records, but the image " + f.image + " has no message option ergaleia.logformat.v1.record"; !strings.Contains(got.stderr, want) || got.stdout != "" {
			t.Errorf("stdout = %q, stderr = %q, want stderr only, containing %q", got.stdout, got.stderr, want)
		}
	})
}

type frozenFixture struct {
	base, baseCatalogue, head, headCatalogue string
}

func newFrozenFixture(t *testing.T) frozenFixture {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{revisionDir + "/a.proto": "a"}
	return frozenFixture{
		base:          writeTree(t, filepath.Join(dir, "base"), files),
		baseCatalogue: writeFile(t, dir, "base.txtpb", []byte(validCatalogue)),
		head:          writeTree(t, filepath.Join(dir, "head"), files),
		headCatalogue: writeFile(t, dir, "head.txtpb", []byte(validCatalogue)),
	}
}

func (f frozenFixture) args(extra ...string) []string {
	return append([]string{"frozen", "--base", f.base, "--base-catalogue", f.baseCatalogue, "--head", f.head, "--head-catalogue", f.headCatalogue}, extra...)
}

func TestRunFrozen(t *testing.T) {
	t.Run("identical releases print nothing", func(t *testing.T) {
		got := execute(newFrozenFixture(t).args()...)
		requireCode(t, got, 0)
		if got.stdout != "" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want both empty", got.stdout, got.stderr)
		}
	})

	t.Run("a missing base means there is no release to compare against", func(t *testing.T) {
		f := newFrozenFixture(t)
		f.base = filepath.Join(t.TempDir(), "no-such-base")

		got := execute(f.args()...)

		requireCode(t, got, 0)
		requireProblemsOnStderr(t, got, f.base+" does not exist: no release to compare against\n")
	})

	t.Run("a missing base still needs every flag", func(t *testing.T) {
		requireCode(t, execute("frozen", "--base", filepath.Join(t.TempDir(), "nope")), 2)
	})

	t.Run("a changed released file", func(t *testing.T) {
		f := newFrozenFixture(t)
		writeFile(t, f.head, revisionDir+"/a.proto", []byte("changed"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.head+"/"+revisionDir+"/a.proto: file of released revision "+revisionDir+" was changed\n")
	})

	t.Run("a released entry that loses later_versions is a problem even with allow-removal", func(t *testing.T) {
		f := newFrozenFixture(t)
		const entry = "entries {\n  vendor: \"claude\"\n  app_version: \"2.1.132\"\n  schema_revision: \"v1\"\n"
		writeFile(t, filepath.Dir(f.baseCatalogue), "base.txtpb", []byte(validCatalogue+entry+"  later_versions: true\n}\n"))
		writeFile(t, filepath.Dir(f.headCatalogue), "head.txtpb", []byte(validCatalogue+entry+"}\n"))
		writeFile(t, f.base, "ergaleia/third_party/claude/v1/session_log.proto", []byte("x"))
		writeFile(t, f.head, "ergaleia/third_party/claude/v1/session_log.proto", []byte("x"))

		for _, extra := range [][]string{nil, {"--allow-removal"}} {
			got := execute(f.args(extra...)...)

			requireCode(t, got, 1)
			requireProblemsOnStderr(t, got, f.baseCatalogue+": entry 2 (vendor \"claude\", app_version \"2.1.132\"): later_versions of a released entry changed from \"true\" to \"false\" in "+f.headCatalogue+"\n")
		}
	})

	t.Run("a removed entry and directory need allow-removal", func(t *testing.T) {
		f := newFrozenFixture(t)
		writeFile(t, filepath.Dir(f.headCatalogue), "head.txtpb", nil)
		if err := os.RemoveAll(filepath.Join(f.head, "ergaleia")); err != nil {
			t.Fatal(err)
		}

		without := execute(f.args()...)
		with := execute(f.args("--allow-removal")...)

		requireCode(t, without, 1)
		if without.stdout != "" || strings.Count(without.stderr, "(--allow-removal)") != 2 {
			t.Errorf("stdout = %q, stderr = %q, want an entry and a directory problem on stderr only", without.stdout, without.stderr)
		}
		requireCode(t, with, 0)
		if with.stdout != "" || with.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want both empty", with.stdout, with.stderr)
		}
	})

	t.Run("a base that is a file", func(t *testing.T) {
		f := newFrozenFixture(t)
		f.base = writeFile(t, t.TempDir(), "base", []byte("x"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.base+": is not a directory\n")
	})

	t.Run("a missing head and unreadable catalogues are all reported", func(t *testing.T) {
		f := newFrozenFixture(t)
		gone := t.TempDir()
		f.head = filepath.Join(gone, "head")
		f.baseCatalogue = filepath.Join(gone, "base.txtpb")
		f.headCatalogue = filepath.Join(gone, "head.txtpb")

		got := execute(f.args()...)

		requireCode(t, got, 1)
		want := f.head + ": cannot read: no such file or directory\n" +
			f.baseCatalogue + ": cannot read: no such file or directory\n" +
			f.headCatalogue + ": cannot read: no such file or directory\n"
		requireProblemsOnStderr(t, got, want)
	})
}

type releaseFixture struct {
	versionMajor                                       string
	baseImage, baseCatalogue, headImage, headCatalogue string
}

func newReleaseFixture(t *testing.T, headFiles ...*descriptorpb.FileDescriptorProto) releaseFixture {
	t.Helper()
	dir := t.TempDir()
	if len(headFiles) == 0 {
		headFiles = []*descriptorpb.FileDescriptorProto{catalogueProto(), vendorProto()}
	}
	return releaseFixture{
		versionMajor:  writeFile(t, dir, "VERSION_MAJOR", []byte("0\n")),
		baseImage:     writeFile(t, dir, "base.binpb", imageBytes(t, catalogueProto(), vendorProto())),
		baseCatalogue: writeFile(t, dir, "base.txtpb", []byte(validCatalogue)),
		headImage:     writeFile(t, dir, "head.binpb", imageBytes(t, headFiles...)),
		headCatalogue: writeFile(t, dir, "head.txtpb", []byte(validCatalogue)),
	}
}

func (f releaseFixture) args(extra ...string) []string {
	return append([]string{
		"release-version", "--version-major", f.versionMajor,
		"--base-image", f.baseImage, "--base-catalogue", f.baseCatalogue,
		"--head-image", f.headImage, "--head-catalogue", f.headCatalogue,
	}, extra...)
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestRunReleaseVersion(t *testing.T) {
	t.Run("the first release prints exactly the version and a newline", func(t *testing.T) {
		got := execute("release-version", "--version-major", writeFile(t, t.TempDir(), "VERSION_MAJOR", []byte("0\n")))
		requireCode(t, got, 0)
		if got.stdout != "v0.1.0\n" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want %q and nothing", got.stdout, got.stderr, "v0.1.0\n")
		}
	})

	t.Run("the first release at major 2", func(t *testing.T) {
		got := execute("release-version", "--version-major", writeFile(t, t.TempDir(), "VERSION_MAJOR", []byte("2\n")))
		requireCode(t, got, 0)
		if got.stdout != "v2.0.0\n" {
			t.Errorf("stdout = %q, want %q", got.stdout, "v2.0.0\n")
		}
	})

	t.Run("nothing changed prints none", func(t *testing.T) {
		got := execute(newReleaseFixture(t).args("--last-tag", "v0.3.1")...)
		requireCode(t, got, 0)
		if got.stdout != "none\n" {
			t.Errorf("stdout = %q, want %q", got.stdout, "none\n")
		}
	})

	t.Run("a contract change prints the next minor", func(t *testing.T) {
		got := execute(newReleaseFixture(t, catalogueProto(), vendorProto("added")).args("--last-tag", "v0.3.1")...)
		requireCode(t, got, 0)
		if got.stdout != "v0.4.0\n" {
			t.Errorf("stdout = %q, want %q", got.stdout, "v0.4.0\n")
		}
	})

	t.Run("a catalogue whitespace change prints the next patch", func(t *testing.T) {
		f := newReleaseFixture(t)
		writeFile(t, filepath.Dir(f.headCatalogue), "head.txtpb", []byte(validCatalogue+"\n"))
		got := execute(f.args("--last-tag", "v0.3.1")...)
		requireCode(t, got, 0)
		if got.stdout != "v0.3.2\n" {
			t.Errorf("stdout = %q, want %q", got.stdout, "v0.3.2\n")
		}
	})

	t.Run("a breaking change at the same major is a problem that prints no version", func(t *testing.T) {
		got := execute(newReleaseFixture(t).args("--last-tag", "v0.3.1", "--breaking")...)
		requireCode(t, got, 1)
		if got.stdout != "" {
			t.Errorf("stdout = %q, want it empty: no version, no problem text", got.stdout)
		}
		if !strings.Contains(got.stderr, "buf breaking reports a breaking change since v0.3.1") || strings.Count(got.stderr, "\n") != 1 {
			t.Errorf("stderr = %q, want one breaking-change problem", got.stderr)
		}
	})

	t.Run("a generation change with identical snapshots prints the next patch and nothing else", func(t *testing.T) {
		f := newReleaseFixture(t)
		writeFile(t, filepath.Dir(f.versionMajor), "VERSION_MAJOR", []byte("1\n"))

		got := execute(f.args("--last-tag", "v1.4.2", "--generation-changed")...)

		requireCode(t, got, 0)
		if got.stdout != "v1.4.3\n" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want %q and nothing", got.stdout, got.stderr, "v1.4.3\n")
		}
	})

	t.Run("the same snapshots without the flag print none", func(t *testing.T) {
		f := newReleaseFixture(t)
		writeFile(t, filepath.Dir(f.versionMajor), "VERSION_MAJOR", []byte("1\n"))

		got := execute(f.args("--last-tag", "v1.4.2")...)

		requireCode(t, got, 0)
		if got.stdout != "none\n" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want %q and nothing", got.stdout, got.stderr, "none\n")
		}
	})

	t.Run("a generation change together with a contract change prints the next minor", func(t *testing.T) {
		f := newReleaseFixture(t, catalogueProto(), vendorProto("added"))
		writeFile(t, filepath.Dir(f.versionMajor), "VERSION_MAJOR", []byte("1\n"))

		got := execute(f.args("--last-tag", "v1.4.2", "--generation-changed")...)

		requireCode(t, got, 0)
		if got.stdout != "v1.5.0\n" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want %q and nothing", got.stdout, got.stderr, "v1.5.0\n")
		}
	})

	t.Run("a generation change is ignored without a last tag", func(t *testing.T) {
		got := execute("release-version", "--version-major", writeFile(t, t.TempDir(), "VERSION_MAJOR", []byte("1\n")), "--generation-changed")

		requireCode(t, got, 0)
		if got.stdout != "v1.0.0\n" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want %q and nothing", got.stdout, got.stderr, "v1.0.0\n")
		}
	})

	t.Run("a generation change is ignored when the major is raised", func(t *testing.T) {
		f := newReleaseFixture(t)
		writeFile(t, filepath.Dir(f.versionMajor), "VERSION_MAJOR", []byte("2\n"))

		got := execute(f.args("--last-tag", "v1.4.2", "--generation-changed")...)

		requireCode(t, got, 0)
		if got.stdout != "v2.0.0\n" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want %q and nothing", got.stdout, got.stderr, "v2.0.0\n")
		}
	})

	t.Run("a breaking change is still refused with a generation change", func(t *testing.T) {
		f := newReleaseFixture(t)
		writeFile(t, filepath.Dir(f.versionMajor), "VERSION_MAJOR", []byte("1\n"))

		got := execute(f.args("--last-tag", "v1.4.2", "--breaking", "--generation-changed")...)

		requireCode(t, got, 1)
		if got.stdout != "" || !strings.Contains(got.stderr, "buf breaking reports a breaking change since v1.4.2") {
			t.Errorf("stdout = %q, stderr = %q, want the breaking problem on stderr only", got.stdout, got.stderr)
		}
	})

	t.Run("a breaking change with the major raised is a release", func(t *testing.T) {
		f := newReleaseFixture(t)
		writeFile(t, filepath.Dir(f.versionMajor), "VERSION_MAJOR", []byte("1\n"))
		got := execute(f.args("--last-tag", "v0.3.1", "--breaking")...)
		requireCode(t, got, 0)
		if got.stdout != "v1.0.0\n" {
			t.Errorf("stdout = %q, want %q", got.stdout, "v1.0.0\n")
		}
	})

	t.Run("a VERSION_MAJOR with the wrong shape", func(t *testing.T) {
		got := execute("release-version", "--version-major", writeFile(t, t.TempDir(), "VERSION_MAJOR", []byte("0")))
		requireCode(t, got, 1)
		if got.stdout != "" || versionLine.MatchString(got.stderr) || !strings.Contains(got.stderr, "VERSION_MAJOR: holds") {
			t.Errorf("stdout = %q, stderr = %q, want a problem naming the file on stderr only", got.stdout, got.stderr)
		}
	})

	t.Run("an unreadable VERSION_MAJOR", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "VERSION_MAJOR")
		got := execute("release-version", "--version-major", missing)
		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, missing+": cannot read: no such file or directory\n")
	})

	t.Run("every unreadable snapshot file is reported when a tag is given", func(t *testing.T) {
		dir := t.TempDir()
		missing := func(name string) string { return filepath.Join(dir, name) }
		got := execute(
			"release-version", "--version-major", missing("VERSION_MAJOR"), "--last-tag", "v0.1.0",
			"--base-image", missing("b.binpb"), "--base-catalogue", missing("b.txtpb"),
			"--head-image", missing("h.binpb"), "--head-catalogue", missing("h.txtpb"),
		)
		requireCode(t, got, 1)
		want := missing("VERSION_MAJOR") + ": cannot read: no such file or directory\n" +
			missing("b.binpb") + ": cannot read: no such file or directory\n" +
			missing("b.txtpb") + ": cannot read: no such file or directory\n" +
			missing("h.binpb") + ": cannot read: no such file or directory\n" +
			missing("h.txtpb") + ": cannot read: no such file or directory\n"
		requireProblemsOnStderr(t, got, want)
	})

	t.Run("snapshot files are not read without a tag", func(t *testing.T) {
		dir := t.TempDir()
		got := execute(
			"release-version", "--version-major", writeFile(t, dir, "VERSION_MAJOR", []byte("0\n")),
			"--base-image", filepath.Join(dir, "missing.binpb"),
		)
		requireCode(t, got, 0)
		if got.stdout != "v0.1.0\n" {
			t.Errorf("stdout = %q, want %q", got.stdout, "v0.1.0\n")
		}
	})

	t.Run("an unparsable tag", func(t *testing.T) {
		got := execute(newReleaseFixture(t).args("--last-tag", "0.3.1")...)
		requireCode(t, got, 1)
		if got.stdout != "" || !strings.HasPrefix(got.stderr, "last tag: ") {
			t.Errorf("stdout = %q, stderr = %q, want a problem naming the last tag on stderr only", got.stdout, got.stderr)
		}
	})

	t.Run("a failure to write the version", func(t *testing.T) {
		var stderr bytes.Buffer
		code := run([]string{"release-version", "--version-major", writeFile(t, t.TempDir(), "VERSION_MAJOR", []byte("0\n"))}, failingWriter{}, &stderr)
		if code != 1 {
			t.Errorf("exit code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "writing the version: disk full") {
			t.Errorf("stderr = %q", stderr.String())
		}
	})
}

const (
	repositoryTemplatePath = "../../buf.gen.go.yaml"
	moduleBase             = "github.com/abrosimov/ergaleia-proto"
)

func TestRunGoTemplate(t *testing.T) {
	t.Run("the repository template at v0.4.0 is written to stdout", func(t *testing.T) {
		got := execute("go-template", "--template", repositoryTemplatePath, "--version", "v0.4.0", "--out", "X")

		requireCode(t, got, 0)
		if got.stderr != "" {
			t.Errorf("stderr = %q, want empty", got.stderr)
		}
		for _, want := range []string{"    out: X\n", "value: " + moduleBase + "\n", "- module=" + moduleBase + "\n", "file_option: go_package\n"} {
			if !strings.Contains(got.stdout, want) {
				t.Errorf("stdout lacks %q:\n%s", want, got.stdout)
			}
		}
		if strings.Contains(got.stdout, "exclude_paths") {
			t.Errorf("stdout excludes paths from the inputs:\n%s", got.stdout)
		}
		if !strings.HasPrefix(got.stdout, "version: v2\n") {
			t.Errorf("stdout does not start with the template: %q", got.stdout)
		}
	})

	t.Run("a major of 3 suffixes the prefix, every go_package override and module=", func(t *testing.T) {
		got := execute("go-template", "--template", repositoryTemplatePath, "--version", "v3.1.0", "--out", "X")

		requireCode(t, got, 0)
		if !strings.Contains(got.stdout, "value: "+moduleBase+"/v3\n") || !strings.Contains(got.stdout, "- module="+moduleBase+"/v3\n") {
			t.Errorf("stdout lacks the /v3 prefix or module=:\n%s", got.stdout)
		}
		var goPackages int
		for _, line := range strings.Split(got.stdout, "\n") {
			value, ok := strings.CutPrefix(strings.TrimSpace(line), "value: ")
			if !ok {
				continue
			}
			goPackages++
			if value != moduleBase+"/v3" && !strings.HasPrefix(value, moduleBase+"/v3/") {
				t.Errorf("value %q is not below %s/v3", value, moduleBase)
			}
		}
		if goPackages < 2 {
			t.Errorf("stdout holds %d values, want the prefix and the go_package overrides:\n%s", goPackages, got.stdout)
		}
	})

	t.Run("a go_package override outside the module is refused and writes no template", func(t *testing.T) {
		template := writeFile(t, t.TempDir(), "buf.gen.go.yaml", []byte("version: v2\nmanaged:\n  override:\n    - file_option: go_package_prefix\n      value: x\n    - file_option: go_package\n      path: a.proto\n      value: example.com/x\nplugins:\n  - remote: r\n    out: .\n"))

		got := execute("go-template", "--template", template, "--version", "v0.4.0", "--out", "X")

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, template+": managed.override go_package \"example.com/x\" is not a package of "+moduleBase+"\n")
		if got.stdout != "" {
			t.Errorf("stdout = %q, want no template", got.stdout)
		}
	})

	t.Run("an unreadable template", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "buf.gen.go.yaml")

		got := execute("go-template", "--template", missing, "--version", "v0.4.0", "--out", "X")

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, missing+": cannot read: no such file or directory\n")
	})

	t.Run("a refused template is named", func(t *testing.T) {
		template := writeFile(t, t.TempDir(), "buf.gen.go.yaml", []byte("version: v1\n"))

		got := execute("go-template", "--template", template, "--version", "v0.4.0", "--out", "X")

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, template+": is not a buf generation template of version v2\n")
	})

	t.Run("a version that is not a tag writes no template", func(t *testing.T) {
		got := execute("go-template", "--template", repositoryTemplatePath, "--version", "0.4.0", "--out", "X")

		requireCode(t, got, 1)
		if got.stdout != "" || !strings.HasPrefix(got.stderr, "version: ") || strings.Count(got.stderr, "\n") != 1 {
			t.Errorf("stdout = %q, stderr = %q, want no template and one problem line naming the version on stderr", got.stdout, got.stderr)
		}
	})

	t.Run("a failure to write the template", func(t *testing.T) {
		var stderr bytes.Buffer

		code := run([]string{"go-template", "--template", repositoryTemplatePath, "--version", "v0.4.0", "--out", "X"}, failingWriter{}, &stderr)

		if code != 1 {
			t.Errorf("exit code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "writing the template: disk full") {
			t.Errorf("stderr = %q", stderr.String())
		}
	})
}

const generatedAntigravityRevision = revisionDir + "/step/step.pb.go"

type assembleFixture struct {
	generated, image, catalogue, sources, out string
}

func newAssembleFixture(t *testing.T) assembleFixture {
	t.Helper()
	dir := t.TempDir()
	return assembleFixture{
		generated: writeTree(t, filepath.Join(dir, "generated"), map[string]string{
			"ergaleia/x/v1/x.pb.go":      "package xv1\n",
			generatedAntigravityRevision: "package step\n",
		}),
		sources: writeTree(t, filepath.Join(dir, "sources"), map[string]string{
			"ergaleia/schemacatalogue/v1/load.go": "package schemacataloguev1\n",
		}),
		image:     writeFile(t, dir, "head.binpb", imageBytes(t, catalogueProto(), vendorProto())),
		catalogue: writeFile(t, dir, "catalogue.txtpb", []byte(validCatalogue)),
		out:       filepath.Join(dir, "module"),
	}
}

func (f assembleFixture) args(extra ...string) []string {
	args := []string{
		"assemble-go", "--version", "v0.4.0", "--generated", f.generated, "--image", f.image,
		"--catalogue", f.catalogue, "--sources", f.sources, "--out", f.out,
	}
	return append(args, extra...)
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatalf("reading %s: %v", root, err)
	}
	return files
}

func requireNothingWritten(t *testing.T, out string) {
	t.Helper()
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s exists after a failed run (stat error: %v), want nothing written", out, err)
	}
}

func TestRunAssembleGo(t *testing.T) {
	t.Run("an absent out is created with the module", func(t *testing.T) {
		f := newAssembleFixture(t)

		got := execute(f.args()...)

		requireCode(t, got, 0)
		if got.stdout != "" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want both empty", got.stdout, got.stderr)
		}
		tree := readTree(t, f.out)
		var names []string
		for name := range tree {
			names = append(names, name)
		}
		slices.Sort(names)
		wantNames := []string{
			"ergaleia/schemacatalogue/v1/catalogue.txtpb",
			"ergaleia/schemacatalogue/v1/load.go",
			generatedAntigravityRevision,
			"ergaleia/x/v1/x.pb.go",
			"go.mod",
		}
		if !slices.Equal(names, wantNames) {
			t.Fatalf("module files = %v, want %v", names, wantNames)
		}
		if tree["ergaleia/schemacatalogue/v1/catalogue.txtpb"] != validCatalogue {
			t.Errorf("catalogue.txtpb = %q, want the catalogue as given", tree["ergaleia/schemacatalogue/v1/catalogue.txtpb"])
		}
		if tree["ergaleia/x/v1/x.pb.go"] != "package xv1\n" || tree[generatedAntigravityRevision] != "package step\n" ||
			tree["ergaleia/schemacatalogue/v1/load.go"] != "package schemacataloguev1\n" {
			t.Errorf("generated or hand-written files were altered: %q", tree)
		}
	})

	t.Run("go.mod is derived from schemacheck's own go.mod", func(t *testing.T) {
		f := newAssembleFixture(t)
		requireCode(t, execute(f.args()...), 0)
		toolData, err := os.ReadFile("go.mod")
		if err != nil {
			t.Fatal(err)
		}
		tool, err := modfile.Parse("go.mod", toolData, nil)
		if err != nil {
			t.Fatal(err)
		}
		release, err := modfile.Parse("go.mod", []byte(readTree(t, f.out)["go.mod"]), nil)
		if err != nil {
			t.Fatalf("the release go.mod does not parse: %v", err)
		}

		if release.Module.Mod.Path != moduleBase {
			t.Errorf("module = %q, want %q", release.Module.Mod.Path, moduleBase)
		}
		if release.Go == nil || release.Go.Version != tool.Go.Version {
			t.Errorf("go directive = %v, want %s", release.Go, tool.Go.Version)
		}
		var protobuf string
		for _, r := range tool.Require {
			if r.Mod.Path == "google.golang.org/protobuf" {
				protobuf = r.Mod.Version
			}
		}
		if len(release.Require) != 1 || release.Require[0].Mod.Path != "google.golang.org/protobuf" || release.Require[0].Mod.Version != protobuf || protobuf == "" {
			t.Errorf("require = %+v, want only protobuf %q", release.Require, protobuf)
		}
	})

	t.Run("a major of 2 gives the /v2 module path", func(t *testing.T) {
		f := newAssembleFixture(t)
		args := f.args()
		args[2] = "v2.0.0"

		requireCode(t, execute(args...), 0)

		release, err := modfile.Parse("go.mod", []byte(readTree(t, f.out)["go.mod"]), nil)
		if err != nil || release.Module.Mod.Path != moduleBase+"/v2" {
			t.Errorf("module = %v (err %v), want %s/v2", release.Module, err, moduleBase)
		}
	})

	t.Run("an existing empty out is filled", func(t *testing.T) {
		f := newAssembleFixture(t)
		if err := os.Mkdir(f.out, 0o750); err != nil {
			t.Fatal(err)
		}

		requireCode(t, execute(f.args()...), 0)

		if _, ok := readTree(t, f.out)["go.mod"]; !ok {
			t.Errorf("go.mod was not written into the existing directory")
		}
	})

	t.Run("an out whose parents are absent is created", func(t *testing.T) {
		f := newAssembleFixture(t)
		f.out = filepath.Join(f.out, "a", "b", "c")

		requireCode(t, execute(f.args()...), 0)

		if _, ok := readTree(t, f.out)["go.mod"]; !ok {
			t.Errorf("go.mod was not written")
		}
	})

	t.Run("two runs write the same module", func(t *testing.T) {
		f := newAssembleFixture(t)
		first := f
		second := f
		first.out += "-1"
		second.out += "-2"
		requireCode(t, execute(first.args()...), 0)
		requireCode(t, execute(second.args()...), 0)

		a, b := readTree(t, first.out), readTree(t, second.out)

		if len(a) != len(b) {
			t.Fatalf("%d files then %d", len(a), len(b))
		}
		for name, data := range a {
			if b[name] != data {
				t.Errorf("%s differs between runs", name)
			}
		}
	})

	t.Run("a non-empty out is refused and left as it was", func(t *testing.T) {
		f := newAssembleFixture(t)
		writeFile(t, f.out, "keep.txt", []byte("mine"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.out+": is not empty\n")
		if tree := readTree(t, f.out); len(tree) != 1 || tree["keep.txt"] != "mine" {
			t.Errorf("out now holds %q, want only keep.txt untouched", tree)
		}
	})

	t.Run("an out that holds only an empty directory is refused", func(t *testing.T) {
		f := newAssembleFixture(t)
		if err := os.MkdirAll(filepath.Join(f.out, "sub"), 0o750); err != nil {
			t.Fatal(err)
		}

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.out+": is not empty\n")
	})

	t.Run("an out that is a file", func(t *testing.T) {
		f := newAssembleFixture(t)
		f.out = writeFile(t, t.TempDir(), "out", []byte("x"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.out+": is not a directory\n")
		if data, err := os.ReadFile(f.out); err != nil || string(data) != "x" {
			t.Errorf("the file was changed: %q (%v)", data, err)
		}
	})

	t.Run("an out below a file cannot be read", func(t *testing.T) {
		f := newAssembleFixture(t)
		file := writeFile(t, t.TempDir(), "file", []byte("x"))
		f.out = filepath.Join(file, "module")

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, f.out+": cannot read: not a directory\n")
	})

	t.Run("every unusable input is reported, in the order of the flags, and nothing is written", func(t *testing.T) {
		dir := t.TempDir()
		file := writeFile(t, dir, "file", []byte("x"))
		out := writeFile(t, filepath.Join(dir, "out"), "keep", []byte("x"))
		missing := func(name string) string { return filepath.Join(dir, name) }

		got := execute(
			"assemble-go", "--version", "v0.4.0", "--generated", missing("generated"), "--image", missing("head.binpb"),
			"--catalogue", missing("catalogue.txtpb"), "--sources", file, "--out", filepath.Dir(out),
		)

		requireCode(t, got, 1)
		want := missing("head.binpb") + ": cannot read: no such file or directory\n" +
			missing("catalogue.txtpb") + ": cannot read: no such file or directory\n" +
			missing("generated") + ": cannot read: no such file or directory\n" +
			file + ": is not a directory\n" +
			filepath.Dir(out) + ": is not empty\n"
		requireProblemsOnStderr(t, got, want)
	})

	t.Run("a version that is not a tag writes nothing", func(t *testing.T) {
		f := newAssembleFixture(t)
		args := f.args()
		args[2] = "0.4.0"

		got := execute(args...)

		requireCode(t, got, 1)
		if got.stdout != "" || !strings.HasPrefix(got.stderr, "version: ") || strings.Count(got.stderr, "\n") != 1 {
			t.Errorf("stdout = %q, stderr = %q, want one problem line naming the version on stderr only", got.stdout, got.stderr)
		}
		requireNothingWritten(t, f.out)
	})

	t.Run("generated Go for an Antigravity revision is written like any other and no descriptor set is", func(t *testing.T) {
		f := newAssembleFixture(t)
		writeFile(t, f.generated, revisionDir+"/gemini_coder/proto/trajectory.pb.go", []byte("package proto\n"))

		got := execute(f.args()...)

		requireCode(t, got, 0)
		if got.stdout != "" || got.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want both empty", got.stdout, got.stderr)
		}
		tree := readTree(t, f.out)
		if tree[revisionDir+"/gemini_coder/proto/trajectory.pb.go"] != "package proto\n" {
			t.Errorf("the generated Antigravity file is missing or altered: %q", tree)
		}
		for name := range tree {
			if strings.HasSuffix(name, ".binpb") || strings.Contains(name, "/revisions/") {
				t.Errorf("the module holds the descriptor-set file %s", name)
			}
		}
	})

	t.Run("a catalogue with later_versions entries is written as given", func(t *testing.T) {
		f := newAssembleFixture(t)
		catalogue := validCatalogue + "entries {\n  vendor: \"claude\"\n  app_version: \"2.1.132\"\n  schema_revision: \"v1\"\n  later_versions: true\n}\n"
		writeFile(t, filepath.Dir(f.catalogue), "catalogue.txtpb", []byte(catalogue))

		requireCode(t, execute(f.args()...), 0)

		if got := readTree(t, f.out)["ergaleia/schemacatalogue/v1/catalogue.txtpb"]; got != catalogue {
			t.Errorf("catalogue.txtpb = %q, want %q", got, catalogue)
		}
	})

	t.Run("a path both the generated Go and the sources write is refused and nothing is written", func(t *testing.T) {
		f := newAssembleFixture(t)
		writeFile(t, f.sources, generatedAntigravityRevision, []byte("package source\n"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, generatedAntigravityRevision+": written by both "+f.generated+" and "+f.sources+"\n")
		requireNothingWritten(t, f.out)
	})

	t.Run("a catalogue that does not parse writes nothing", func(t *testing.T) {
		f := newAssembleFixture(t)
		writeFile(t, filepath.Dir(f.catalogue), "catalogue.txtpb", []byte("bogus: 1\n"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if want := f.catalogue + ": does not parse as ergaleia.schemacatalogue.v1.Catalogue"; got.stdout != "" || !strings.Contains(got.stderr, want) {
			t.Errorf("stdout = %q, stderr = %q, want stderr only, containing %q", got.stdout, got.stderr, want)
		}
		requireNothingWritten(t, f.out)
	})

	t.Run("a file that is also a directory of the module is refused and writes nothing", func(t *testing.T) {
		f := newAssembleFixture(t)
		writeFile(t, f.generated, "x", []byte("a file"))
		writeFile(t, f.sources, "x/y", []byte("below it"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		requireProblemsOnStderr(t, got, "x/y: written by "+f.sources+", lies below the file x written by "+f.generated+"\n")
		requireNothingWritten(t, f.out)
	})

	t.Run("the same conflict leaves an existing empty out empty", func(t *testing.T) {
		f := newAssembleFixture(t)
		writeFile(t, f.generated, "x", []byte("a file"))
		writeFile(t, f.sources, "x/y", []byte("below it"))
		if err := os.Mkdir(f.out, 0o750); err != nil {
			t.Fatal(err)
		}

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if got.stdout != "" || !strings.Contains(got.stderr, "x/y: written by") || !strings.Contains(got.stderr, "lies below the file x") {
			t.Errorf("stdout = %q, stderr = %q, want the nesting problem on stderr only", got.stdout, got.stderr)
		}
		if entries, err := os.ReadDir(f.out); err != nil || len(entries) != 0 {
			t.Errorf("out holds %v (%v), want it still empty", entries, err)
		}
	})
}
