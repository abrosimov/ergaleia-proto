package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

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

	for _, sub := range []string{"catalogue", "frozen", "release-version"} {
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

	t.Run("a problem is printed on stdout with exit 1", func(t *testing.T) {
		f := newCatalogueFixture(t)
		writeFile(t, filepath.Dir(f.catalogue), "catalogue.txtpb", []byte(strings.Replace(validCatalogue, goodSHA, "short", 1)))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		want := f.catalogue + ": entry 1 (vendor \"antigravity\", app_version \"1.6.4\"): source_sha256 \"short\" is not 64 lowercase hexadecimal characters\n"
		if got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
	})

	t.Run("every unreadable input is reported", func(t *testing.T) {
		dir := t.TempDir()
		missing := func(name string) string { return filepath.Join(dir, name) }

		got := execute("catalogue", "--image", missing("no.binpb"), "--catalogue", missing("no.txtpb"), "--proto-root", missing("no-proto"))

		requireCode(t, got, 1)
		want := missing("no.binpb") + ": cannot read: no such file or directory\n" +
			missing("no.txtpb") + ": cannot read: no such file or directory\n" +
			missing("no-proto") + ": cannot read: no such file or directory\n"
		if got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
	})

	t.Run("a proto root that is a file", func(t *testing.T) {
		f := newCatalogueFixture(t)
		f.protoRoot = writeFile(t, t.TempDir(), "root", []byte("x"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if want := f.protoRoot + ": is not a directory\n"; got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
	})

	t.Run("an image that is not a protobuf", func(t *testing.T) {
		f := newCatalogueFixture(t)
		writeFile(t, filepath.Dir(f.image), "image.binpb", []byte{0xff, 0xff, 0xff})

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if !strings.HasPrefix(got.stdout, f.image+": ") || strings.Count(got.stdout, "\n") != 1 {
			t.Errorf("stdout = %q, want one line naming the image", got.stdout)
		}
	})

	t.Run("a missing revision directory is found through the real file system", func(t *testing.T) {
		f := newCatalogueFixture(t)
		f.protoRoot = writeTree(t, filepath.Join(t.TempDir(), "proto"), map[string]string{"ergaleia/transcript/v1/transcript.proto": "x"})

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if !strings.Contains(got.stdout, "revision directory "+f.protoRoot+"/"+revisionDir+" does not exist") {
			t.Errorf("stdout = %q", got.stdout)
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
		if want := f.base + " does not exist: no release to compare against\n"; got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
	})

	t.Run("a missing base still needs every flag", func(t *testing.T) {
		requireCode(t, execute("frozen", "--base", filepath.Join(t.TempDir(), "nope")), 2)
	})

	t.Run("a changed released file", func(t *testing.T) {
		f := newFrozenFixture(t)
		writeFile(t, f.head, revisionDir+"/a.proto", []byte("changed"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		want := f.head + "/" + revisionDir + "/a.proto: file of released revision " + revisionDir + " was changed\n"
		if got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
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
		if strings.Count(without.stdout, "(--allow-removal)") != 2 {
			t.Errorf("stdout = %q, want an entry and a directory problem", without.stdout)
		}
		requireCode(t, with, 0)
		if with.stdout != "" {
			t.Errorf("stdout = %q, want empty", with.stdout)
		}
	})

	t.Run("a base that is a file", func(t *testing.T) {
		f := newFrozenFixture(t)
		f.base = writeFile(t, t.TempDir(), "base", []byte("x"))

		got := execute(f.args()...)

		requireCode(t, got, 1)
		if want := f.base + ": is not a directory\n"; got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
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
		if got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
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
		if versionLine.MatchString(got.stdout) || got.stdout == "none\n" {
			t.Errorf("stdout = %q, want a problem line, not a version", got.stdout)
		}
		if !strings.Contains(got.stdout, "buf breaking reports a breaking change since v0.3.1") || strings.Count(got.stdout, "\n") != 1 {
			t.Errorf("stdout = %q", got.stdout)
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
		if versionLine.MatchString(got.stdout) || !strings.Contains(got.stdout, "VERSION_MAJOR: holds") {
			t.Errorf("stdout = %q, want a problem naming the file", got.stdout)
		}
	})

	t.Run("an unreadable VERSION_MAJOR", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "VERSION_MAJOR")
		got := execute("release-version", "--version-major", missing)
		requireCode(t, got, 1)
		if want := missing + ": cannot read: no such file or directory\n"; got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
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
		if got.stdout != want {
			t.Errorf("stdout = %q, want %q", got.stdout, want)
		}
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
		if !strings.HasPrefix(got.stdout, "last tag: ") {
			t.Errorf("stdout = %q, want a problem naming the last tag", got.stdout)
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
