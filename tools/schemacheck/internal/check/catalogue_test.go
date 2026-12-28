package check_test

import (
	"cmp"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

const catalogueName = "catalogue/catalogue.txtpb"

func catalogueImage(t *testing.T) check.Image {
	t.Helper()
	return mustImage(t,
		catalogueFile(),
		vendorFile(),
		protoFile("ergaleia/third_party/antigravity/v2/other.proto", "antigravity.v2", message{"Other", []string{"id"}}),
		protoFile("ergaleia/third_party/antigravity/v1_6_4_extra/extra.proto", "antigravity.v1_6_4_extra", message{"Extra", []string{"id"}}),
		protoFile("ergaleia/transcript/v1/transcript.proto", "ergaleia.transcript.v1", message{"Transcript", []string{"id"}}),
		protoFile("ergaleia/third_party/codex/v1/step.proto", "codex.v1", message{"Step", []string{"id"}}, message{"Metadata", []string{"id"}}),
	)
}

func revisionTree() fstest.MapFS {
	return tree(map[string]string{
		revisionDir + "/step.proto":               "x",
		"ergaleia/transcript/v1/transcript.proto": "x",
	})
}

func noVendorTree() fstest.MapFS {
	return tree(map[string]string{"ergaleia/transcript/v1/transcript.proto": "x"})
}

func treeWith(base fstest.MapFS, files ...string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, f := range base {
		m[name] = f
	}
	for _, name := range files {
		m[name] = &fstest.MapFile{Data: []byte("x")}
	}
	return m
}

func codexEntry() entry {
	return entry{
		vendor: "codex", appVersion: "1.6.4", revision: "v1",
		step: "codex.v1.Step", metadata: "codex.v1.Metadata", sha: goodSHA,
	}
}

func TestCheckCatalogue(t *testing.T) {
	img := catalogueImage(t)

	with := func(mutate func(*entry)) string {
		e := validEntry()
		mutate(&e)
		return catalogueText(e)
	}

	tests := []struct {
		name      string
		catalogue string
		root      fstest.MapFS
		want      []string
	}{
		{
			name:      "valid catalogue",
			catalogue: catalogueText(validEntry()),
			root:      revisionTree(),
		},
		{
			name:      "several application versions share one revision",
			catalogue: catalogueText(validEntry(), func() entry { e := validEntry(); e.appVersion = "1.6.5"; return e }()),
			root:      revisionTree(),
		},
		{
			name:      "the same app_version under two vendors is not a duplicate",
			catalogue: catalogueText(validEntry(), codexEntry()),
			root:      treeWith(revisionTree(), "ergaleia/third_party/codex/v1/step.proto"),
		},
		{
			name:      "empty metadata_message is allowed",
			catalogue: with(func(e *entry) { e.metadata = "" }),
			root:      revisionTree(),
		},
		{
			name:      "empty step_message",
			catalogue: with(func(e *entry) { e.step = "" }),
			root:      revisionTree(),
			want:      []string{"step_message is empty"},
		},
		{
			name:      "empty vendor",
			catalogue: with(func(e *entry) { e.vendor = "" }),
			root:      noVendorTree(),
			want:      []string{"vendor is empty"},
		},
		{
			name:      "empty app_version",
			catalogue: with(func(e *entry) { e.appVersion = "" }),
			root:      revisionTree(),
			want:      []string{"app_version is empty"},
		},
		{
			name:      "empty schema_revision",
			catalogue: with(func(e *entry) { e.revision = "" }),
			root:      noVendorTree(),
			want:      []string{"schema_revision is empty"},
		},
		{
			name:      "revision directory is missing",
			catalogue: catalogueText(validEntry()),
			root:      tree(map[string]string{"ergaleia/transcript/v1/transcript.proto": "x"}),
			want:      []string{"revision directory proto/" + revisionDir + " does not exist"},
		},
		{
			name:      "revision directory is a file",
			catalogue: catalogueText(validEntry()),
			root:      tree(map[string]string{revisionDir: "x"}),
			want:      []string{"revision directory proto/" + revisionDir + " does not exist"},
		},
		{
			name:      "step_message is not in the image",
			catalogue: with(func(e *entry) { e.step = "antigravity.v1_6_4.Missing" }),
			root:      revisionTree(),
			want:      []string{"step_message antigravity.v1_6_4.Missing is not in the image image.binpb"},
		},
		{
			name:      "step_message names an enum",
			catalogue: with(func(e *entry) { e.step = "antigravity.v1_6_4.Kind" }),
			root:      revisionTree(),
			want:      []string{"step_message antigravity.v1_6_4.Kind is not a message"},
		},
		{
			name:      "step_message names a package",
			catalogue: with(func(e *entry) { e.step = "antigravity.v1_6_4" }),
			root:      revisionTree(),
			want:      []string{"step_message"},
		},
		{
			name:      "step_message names a field",
			catalogue: with(func(e *entry) { e.step = "antigravity.v1_6_4.Step.id" }),
			root:      revisionTree(),
			want:      []string{"step_message antigravity.v1_6_4.Step.id is not a message"},
		},
		{
			name:      "step_message with a leading dot",
			catalogue: with(func(e *entry) { e.step = "." + stepMessage }),
			root:      revisionTree(),
			want:      []string{"is not a valid fully qualified message name"},
		},
		{
			name:      "step_message is not a valid name",
			catalogue: with(func(e *entry) { e.step = "not a name!" }),
			root:      revisionTree(),
			want:      []string{`step_message "not a name!" is not a valid fully qualified message name`},
		},
		{
			name:      "metadata_message is not in the image",
			catalogue: with(func(e *entry) { e.metadata = "antigravity.v1_6_4.Missing" }),
			root:      revisionTree(),
			want:      []string{"metadata_message antigravity.v1_6_4.Missing is not in the image"},
		},
		{
			name:      "step_message defined in another revision",
			catalogue: with(func(e *entry) { e.step = "antigravity.v2.Other" }),
			root:      revisionTree(),
			want:      []string{"step_message antigravity.v2.Other is defined in ergaleia/third_party/antigravity/v2/other.proto, outside the revision directory " + revisionDir},
		},
		{
			name:      "metadata_message defined in another revision",
			catalogue: with(func(e *entry) { e.metadata = "antigravity.v2.Other" }),
			root:      revisionTree(),
			want:      []string{"metadata_message antigravity.v2.Other is defined in ergaleia/third_party/antigravity/v2/other.proto, outside the revision directory " + revisionDir},
		},
		{
			name:      "step_message defined in a directory sharing the revision name as a prefix",
			catalogue: with(func(e *entry) { e.step = "antigravity.v1_6_4_extra.Extra" }),
			root:      revisionTree(),
			want:      []string{"step_message antigravity.v1_6_4_extra.Extra is defined in ergaleia/third_party/antigravity/v1_6_4_extra/extra.proto, outside the revision directory " + revisionDir},
		},
		{
			name:      "step_message defined outside every vendor",
			catalogue: with(func(e *entry) { e.step = "ergaleia.transcript.v1.Transcript" }),
			root:      revisionTree(),
			want:      []string{"outside the revision directory"},
		},
		{
			name:      "source_sha256 empty",
			catalogue: with(func(e *entry) { e.sha = "" }),
			root:      revisionTree(),
			want:      []string{"source_sha256 \"\" is not 64 lowercase hexadecimal characters"},
		},
		{
			name:      "source_sha256 one character short",
			catalogue: with(func(e *entry) { e.sha = strings.Repeat("a", 63) }),
			root:      revisionTree(),
			want:      []string{"source_sha256"},
		},
		{
			name:      "source_sha256 one character long",
			catalogue: with(func(e *entry) { e.sha = strings.Repeat("a", 65) }),
			root:      revisionTree(),
			want:      []string{"source_sha256"},
		},
		{
			name:      "source_sha256 uppercase",
			catalogue: with(func(e *entry) { e.sha = strings.Repeat("A", 64) }),
			root:      revisionTree(),
			want:      []string{"source_sha256"},
		},
		{
			name:      "source_sha256 not hexadecimal",
			catalogue: with(func(e *entry) { e.sha = strings.Repeat("a", 63) + "g" }),
			root:      revisionTree(),
			want:      []string{"source_sha256"},
		},
		{
			name:      "source_sha256 lower and upper bounds of the hex alphabet are accepted",
			catalogue: with(func(e *entry) { e.sha = strings.Repeat("0", 32) + strings.Repeat("f", 31) + "9" }),
			root:      revisionTree(),
		},
		{
			name:      "vendor climbing out of the tree",
			catalogue: with(func(e *entry) { e.vendor = "../x" }),
			root:      noVendorTree(),
			want:      []string{`vendor "../x" is not a single path segment`},
		},
		{
			name:      "vendor is a dot",
			catalogue: with(func(e *entry) { e.vendor = "." }),
			root:      noVendorTree(),
			want:      []string{`vendor "." is not a single path segment`},
		},
		{
			name:      "vendor is a double dot",
			catalogue: with(func(e *entry) { e.vendor = ".." }),
			root:      noVendorTree(),
			want:      []string{`vendor ".." is not a single path segment`},
		},
		{
			name:      "vendor holds a backslash",
			catalogue: with(func(e *entry) { e.vendor = `a\b` }),
			root:      noVendorTree(),
			want:      []string{`is not a single path segment`},
		},
		{
			name:      "schema_revision holds a slash",
			catalogue: with(func(e *entry) { e.revision = "a/b" }),
			root:      noVendorTree(),
			want:      []string{`schema_revision "a/b" is not a single path segment`},
		},
		{
			name:      "schema_revision climbing out of the tree",
			catalogue: with(func(e *entry) { e.revision = ".." }),
			root:      noVendorTree(),
			want:      []string{`schema_revision ".." is not a single path segment`},
		},
		{
			name: "vendor and schema_revision both not path segments",
			catalogue: with(func(e *entry) {
				e.vendor = "../x"
				e.revision = "a/b"
			}),
			root: noVendorTree(),
			want: []string{`vendor "../x" is not a single path segment`, `schema_revision "a/b" is not a single path segment`},
		},
		{
			name: "two problems in one entry are both reported",
			catalogue: with(func(e *entry) {
				e.sha = "short"
				e.step = ""
			}),
			root: revisionTree(),
			want: []string{"step_message is empty", "source_sha256"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := check.CheckCatalogue(
				img,
				check.File{Name: catalogueName, Data: []byte(tt.catalogue)},
				check.Dir{Name: "proto", FS: tt.root},
			)
			requireProblems(t, problems, tt.want...)
			for _, p := range problems {
				if !strings.HasPrefix(p.Where, catalogueName+": entry 1 (vendor ") {
					t.Errorf("Where = %q, want it to name the catalogue and entry 1", p.Where)
				}
			}
		})
	}
}

func TestCheckCatalogueNamesTheEntryOfEachProblem(t *testing.T) {
	img := catalogueImage(t)
	bad := validEntry()
	bad.sha = "short"
	second := validEntry()
	second.appVersion = "1.6.5"
	third := bad
	third.appVersion = "1.6.6"

	problems := check.CheckCatalogue(
		img,
		check.File{Name: catalogueName, Data: []byte(catalogueText(bad, second, third))},
		check.Dir{Name: "proto", FS: revisionTree()},
	)

	requireProblems(t, problems, "source_sha256", "source_sha256")
	if want := `catalogue/catalogue.txtpb: entry 1 (vendor "antigravity", app_version "1.6.4")`; problems[0].Where != want {
		t.Errorf("problems[0].Where = %q, want %q", problems[0].Where, want)
	}
	if want := `catalogue/catalogue.txtpb: entry 3 (vendor "antigravity", app_version "1.6.6")`; problems[1].Where != want {
		t.Errorf("problems[1].Where = %q, want %q", problems[1].Where, want)
	}
}

func TestCheckCatalogueDuplicates(t *testing.T) {
	img := catalogueImage(t)
	dupe := validEntry()

	t.Run("the second entry duplicates the first", func(t *testing.T) {
		problems := check.CheckCatalogue(
			img,
			check.File{Name: catalogueName, Data: []byte(catalogueText(validEntry(), dupe))},
			check.Dir{Name: "proto", FS: revisionTree()},
		)
		requireProblems(t, problems, "duplicates entry 1")
		if !strings.Contains(problems[0].Where, "entry 2 ") {
			t.Errorf("Where = %q, want it to name entry 2", problems[0].Where)
		}
	})

	t.Run("every later copy points at the first", func(t *testing.T) {
		problems := check.CheckCatalogue(
			img,
			check.File{Name: catalogueName, Data: []byte(catalogueText(validEntry(), dupe, dupe))},
			check.Dir{Name: "proto", FS: revisionTree()},
		)
		requireProblems(t, problems, "duplicates entry 1", "duplicates entry 1")
		if !strings.Contains(problems[1].Where, "entry 3 ") {
			t.Errorf("Where = %q, want it to name entry 3", problems[1].Where)
		}
	})

	t.Run("a duplicate pair with an empty vendor is reported as empty, not as a duplicate", func(t *testing.T) {
		blank := validEntry()
		blank.vendor = ""
		problems := check.CheckCatalogue(
			img,
			check.File{Name: catalogueName, Data: []byte(catalogueText(blank, blank))},
			check.Dir{Name: "proto", FS: noVendorTree()},
		)
		requireProblems(t, problems, "vendor is empty", "vendor is empty")
	})
}

func TestCheckCatalogueCatalogueDoesNotParse(t *testing.T) {
	img := catalogueImage(t)
	tests := []struct {
		name string
		data string
	}{
		{"unknown field", "entries {\n  vendor: \"antigravity\"\n  bogus: \"x\"\n}\n"},
		{"unknown top-level field", "bogus: 1\n"},
		{"unterminated message", "entries {\n"},
		{"wrong value type", "entries {\n  vendor: 5\n}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := check.CheckCatalogue(
				img,
				check.File{Name: catalogueName, Data: []byte(tt.data)},
				check.Dir{Name: "proto", FS: revisionTree()},
			)
			requireProblems(t, problems, "does not parse as ergaleia.schemacatalogue.v1.Catalogue")
			if problems[0].Where != catalogueName {
				t.Errorf("Where = %q, want %q", problems[0].Where, catalogueName)
			}
		})
	}
}

func TestCheckCatalogueImageLacksTheCatalogueShape(t *testing.T) {
	tests := []struct {
		name  string
		files []*descriptorpb.FileDescriptorProto
		want  string
	}{
		{
			name:  "image without the Catalogue message",
			files: []*descriptorpb.FileDescriptorProto{vendorFile()},
			want:  "message ergaleia.schemacatalogue.v1.Catalogue is not in the image",
		},
		{
			name: "Catalogue is an enum",
			files: []*descriptorpb.FileDescriptorProto{{
				Name:    proto.String(cataloguePath),
				Package: proto.String("ergaleia.schemacatalogue.v1"),
				Syntax:  proto.String("proto3"),
				EnumType: []*descriptorpb.EnumDescriptorProto{{
					Name:  proto.String("Catalogue"),
					Value: []*descriptorpb.EnumValueDescriptorProto{{Name: proto.String("CATALOGUE_UNSPECIFIED"), Number: proto.Int32(0)}},
				}},
			}},
			want: "ergaleia.schemacatalogue.v1.Catalogue is not a message",
		},
		{
			name: "entries is not repeated",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(c, _ *descriptorpb.DescriptorProto) {
				c.Field[0].Label = descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum()
			})},
			want: "has no repeated message field entries",
		},
		{
			name: "entries is renamed",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(c, _ *descriptorpb.DescriptorProto) {
				c.Field[0].Name = proto.String("items")
			})},
			want: "has no repeated message field entries",
		},
		{
			name: "vendor is an integer",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) {
				e.Field[0].Type = descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum()
			})},
			want: "ergaleia.schemacatalogue.v1.Entry has no singular string field vendor",
		},
		{
			name: "source_sha256 is repeated",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) {
				e.Field[5].Label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
			})},
			want: "has no singular string field source_sha256",
		},
		{
			name: "metadata_message is missing",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) {
				e.Field = append(e.Field[:4], e.Field[5:]...)
			})},
			want: "has no singular string field metadata_message",
		},
		{
			name: "later_versions is a string",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) {
				e.Field[6] = stringField("later_versions", 7)
			})},
			want: "ergaleia.schemacatalogue.v1.Entry field later_versions is not a singular bool",
		},
		{
			name: "later_versions is repeated",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) {
				e.Field[6].Label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
			})},
			want: "field later_versions is not a singular bool",
		},
		{
			name: "later_versions is an integer",
			files: []*descriptorpb.FileDescriptorProto{catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) {
				e.Field[6].Type = descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum()
			})},
			want: "field later_versions is not a singular bool",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img := mustImage(t, tt.files...)

			problems := check.CheckCatalogue(
				img,
				check.File{Name: catalogueName, Data: []byte(catalogueText(validEntry()))},
				check.Dir{Name: "proto", FS: revisionTree()},
			)

			requireProblems(t, problems, tt.want)
			if problems[0].Where != img.Name {
				t.Errorf("Where = %q, want the image name %q", problems[0].Where, img.Name)
			}
		})
	}
}

func TestCheckCatalogueImageWithoutLaterVersions(t *testing.T) {
	withoutField := mustImage(t, catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) { e.Field = e.Field[:6] }), vendorFile())

	t.Run("an image and a catalogue without the field are accepted", func(t *testing.T) {
		problems := check.CheckCatalogue(
			withoutField,
			check.File{Name: catalogueName, Data: []byte(catalogueText(validEntry()))},
			check.Dir{Name: "proto", FS: revisionTree()},
		)

		requireNoProblems(t, problems)
	})

	t.Run("a catalogue that sets the field is refused by an image without it", func(t *testing.T) {
		problems := check.CheckCatalogue(
			withoutField,
			check.File{Name: catalogueName, Data: []byte(catalogueText(laterEntry()))},
			check.Dir{Name: "proto", FS: noVendorTree()},
		)

		requireProblems(t, problems, "does not parse as ergaleia.schemacatalogue.v1.Catalogue")
		if problems[0].Where != catalogueName {
			t.Errorf("Where = %q, want %q", problems[0].Where, catalogueName)
		}
	})
}

func TestCheckCatalogueLaterVersions(t *testing.T) {
	const where = catalogueName + `: entry 1 (vendor "claude", app_version "2.1.132")`
	const noOption = "later_versions needs a revision of JSON records, but no message under " + laterDir + " carries the option " + recordOptionName
	const noExtension = "later_versions needs a revision of JSON records, but the image image.binpb has no message option " + recordOptionName

	root := treeWith(noVendorTree(), laterDir+"/session_log.proto")
	file := func(name string, messages ...*descriptorpb.DescriptorProto) *descriptorpb.FileDescriptorProto {
		return messageFile(laterDir+"/"+name, "claude.v1", messages...)
	}
	recordImageOf := func(files ...*descriptorpb.FileDescriptorProto) check.Image {
		return recordImage(t, messageOptionsRef, files...)
	}
	asText := func(mutate func(*entry)) string {
		e := laterEntry()
		mutate(&e)
		return catalogueText(e)
	}
	withoutLaterVersions := func(mutate func(*entry)) string {
		e := laterEntry()
		e.laterVersions = false
		mutate(&e)
		return catalogueText(e)
	}

	tests := []struct {
		name      string
		img       check.Image
		catalogue string
		root      fstest.MapFS
		where     string
		want      []string
	}{
		{
			name:      "a revision with a record message needs no step_message, metadata_message or source_sha256",
			img:       recordImageOf(file("session_log.proto", recordMessage("Record"))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
		},
		{
			name:      "the record option only on a nested message",
			img:       recordImageOf(file("session_log.proto", plainMessage("Outer", recordMessage("Inner")))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
		},
		{
			name:      "the record option two levels down",
			img:       recordImageOf(file("session_log.proto", plainMessage("Outer", plainMessage("Mid", recordMessage("Inner"))))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
		},
		{
			name: "the record option on a later top-level message after messages without it",
			img: recordImageOf(file("session_log.proto",
				plainMessage("A", plainMessage("A1")),
				plainMessage("B"),
				recordMessage("C"),
			)),
			catalogue: catalogueText(laterEntry()),
			root:      root,
		},
		{
			name: "the record option in a second file of the revision",
			img: recordImageOf(
				file("a.proto", plainMessage("Plain")),
				file("b.proto", recordMessage("Record")),
			),
			catalogue: catalogueText(laterEntry()),
			root:      root,
		},
		{
			name:      "the record option in a subdirectory of the revision",
			img:       recordImageOf(file("sub/dir/x.proto", recordMessage("Record"))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
		},
		{
			name:      "step_message set",
			img:       recordImageOf(file("session_log.proto", recordMessage("Record"))),
			catalogue: asText(func(e *entry) { e.step = stepMessage }),
			root:      root,
			want:      []string{`step_message is "` + stepMessage + `"; an entry with later_versions leaves it empty`},
		},
		{
			name:      "metadata_message set",
			img:       recordImageOf(file("session_log.proto", recordMessage("Record"))),
			catalogue: asText(func(e *entry) { e.metadata = "no.such.Message" }),
			root:      root,
			want:      []string{`metadata_message is "no.such.Message"; an entry with later_versions leaves it empty`},
		},
		{
			name:      "source_sha256 set",
			img:       recordImageOf(file("session_log.proto", recordMessage("Record"))),
			catalogue: asText(func(e *entry) { e.sha = "short" }),
			root:      root,
			want:      []string{`source_sha256 is "short"; an entry with later_versions leaves it empty`},
		},
		{
			name: "all three set",
			img:  recordImageOf(file("session_log.proto", recordMessage("Record"))),
			catalogue: asText(func(e *entry) {
				e.step = stepMessage
				e.metadata = metadataMessage
				e.sha = goodSHA
			}),
			root: root,
			want: []string{
				`step_message is "` + stepMessage + `"; an entry with later_versions leaves it empty`,
				`metadata_message is "` + metadataMessage + `"; an entry with later_versions leaves it empty`,
				`source_sha256 is "` + goodSHA + `"; an entry with later_versions leaves it empty`,
			},
		},
		{
			name:      "no message of the revision carries the record option",
			img:       recordImageOf(file("session_log.proto", plainMessage("Plain", plainMessage("Nested")))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
			want:      []string{noOption},
		},
		{
			name:      "a record message only in a directory sharing the revision name as a prefix",
			img:       recordImageOf(file("session_log.proto", plainMessage("Plain")), messageFile("ergaleia/third_party/claude/v1x/log.proto", "claude.v1x", recordMessage("Record"))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
			want:      []string{noOption},
		},
		{
			name:      "a record message only in another vendor",
			img:       recordImageOf(file("session_log.proto", plainMessage("Plain")), messageFile("ergaleia/third_party/codex/v1/log.proto", "codex.v1", recordMessage("Record"))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
			want:      []string{noOption},
		},
		{
			name:      "the record number holding a varint is not the record option",
			img:       recordImageOf(file("session_log.proto", &descriptorpb.DescriptorProto{Name: proto.String("Odd"), Options: recordOptions(protowire.VarintType)})),
			catalogue: catalogueText(laterEntry()),
			root:      root,
			want:      []string{noOption},
		},
		{
			name:      "an image without the record extension",
			img:       mustImage(t, catalogueFile(), file("session_log.proto", recordMessage("Record"))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
			want:      []string{noExtension},
		},
		{
			name:      "a record extension of field options",
			img:       recordImage(t, fieldOptionsRef, file("session_log.proto", recordMessage("Record"))),
			catalogue: catalogueText(laterEntry()),
			root:      root,
			want:      []string{noExtension},
		},
		{
			name: "a message named like the record extension",
			img: mustImage(t, catalogueFile(),
				messageFile("ergaleia/logformat/v1/record.proto", "ergaleia.logformat.v1", plainMessage("record")),
				file("session_log.proto", recordMessage("Record")),
			),
			catalogue: catalogueText(laterEntry()),
			root:      root,
			want:      []string{noExtension},
		},
		{
			name:      "a missing revision directory is the only problem",
			img:       recordImageOf(file("session_log.proto", recordMessage("Record"))),
			catalogue: catalogueText(laterEntry()),
			root:      noVendorTree(),
			want:      []string{"revision directory proto/" + laterDir + " does not exist"},
		},
		{
			name:      "later_versions false keeps the old rules and needs no record message",
			img:       recordImageOf(vendorFile()),
			catalogue: strings.Replace(catalogueText(validEntry()), "}\n", "  later_versions: false\n}\n", 1),
			root:      revisionTree(),
			where:     catalogueName + `: entry 1 (vendor "antigravity", app_version "1.6.4")`,
		},
		{
			name:      "an entry without later_versions still needs a step_message and a source_sha256",
			img:       recordImageOf(file("session_log.proto", recordMessage("Record"))),
			catalogue: withoutLaterVersions(func(*entry) {}),
			root:      root,
			want:      []string{"step_message is empty", `source_sha256 "" is not 64 lowercase hexadecimal characters`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := check.CheckCatalogue(
				tt.img,
				check.File{Name: catalogueName, Data: []byte(tt.catalogue)},
				check.Dir{Name: "proto", FS: tt.root},
			)

			requireProblems(t, problems, tt.want...)
			for _, p := range problems {
				if wantWhere := cmp.Or(tt.where, where); p.Where != wantWhere {
					t.Errorf("Where = %q, want %q", p.Where, wantWhere)
				}
			}
		})
	}
}

type failingReadDirFS struct {
	fstest.MapFS
	name string
}

func (f failingReadDirFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.name {
		return nil, errors.New("boom")
	}
	return f.MapFS.ReadDir(name)
}

func TestCheckCatalogueCoverage(t *testing.T) {
	const missingEntry = "revision directory has no entry in " + catalogueName
	const missingVendor = "vendor directory has no revision directory and no entry in " + catalogueName
	img := catalogueImage(t)
	uncovered := func(dir string) check.Problem {
		return check.Problem{Where: "proto/ergaleia/third_party/" + dir, What: missingEntry}
	}
	emptyDir := &fstest.MapFile{Mode: fs.ModeDir | 0o755}

	tests := []struct {
		name      string
		catalogue string
		root      fstest.MapFS
		want      []check.Problem
	}{
		{
			name:      "a revision directory with no entry",
			catalogue: catalogueText(validEntry()),
			root:      treeWith(revisionTree(), "ergaleia/third_party/antigravity/v2/other.proto"),
			want:      []check.Problem{uncovered("antigravity/v2")},
		},
		{
			name:      "every uncovered revision directory is named in directory order",
			catalogue: catalogueText(validEntry()),
			root: treeWith(revisionTree(),
				"ergaleia/third_party/codex/v1/step.proto",
				"ergaleia/third_party/antigravity/v2/other.proto",
				"ergaleia/third_party/antigravity/v1_6_4_extra/extra.proto",
			),
			want: []check.Problem{uncovered("antigravity/v1_6_4_extra"), uncovered("antigravity/v2"), uncovered("codex/v1")},
		},
		{
			name:      "an entry of another vendor with the same revision name does not cover it",
			catalogue: catalogueText(codexEntry()),
			root:      treeWith(noVendorTree(), "ergaleia/third_party/codex/v1/step.proto", "ergaleia/third_party/claude/v1/session_log.proto"),
			want:      []check.Problem{uncovered("claude/v1")},
		},
		{
			name:      "an entry of the same vendor with another revision does not cover it",
			catalogue: catalogueText(validEntry()),
			root:      treeWith(revisionTree(), "ergaleia/third_party/antigravity/v1_6_5/step.proto"),
			want:      []check.Problem{uncovered("antigravity/v1_6_5")},
		},
		{
			name:      "a vendor directory with no revision directory and no entry",
			catalogue: catalogueText(validEntry()),
			root:      treeWith(revisionTree(), "ergaleia/third_party/gemini/NOTES.md"),
			want:      []check.Problem{{Where: "proto/ergaleia/third_party/gemini", What: missingVendor}},
		},
		{
			name:      "an empty vendor directory",
			catalogue: "",
			root:      fstest.MapFS{"ergaleia/third_party/gemini": emptyDir},
			want:      []check.Problem{{Where: "proto/ergaleia/third_party/gemini", What: missingVendor}},
		},
		{
			name:      "files beside the vendor directories and the revision directories are ignored",
			catalogue: catalogueText(validEntry()),
			root:      treeWith(revisionTree(), "ergaleia/third_party/README.md", "ergaleia/third_party/antigravity/NOTES.txt"),
		},
		{
			name:      "no ergaleia/third_party directory means nothing to cover",
			catalogue: "",
			root:      noVendorTree(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := check.CheckCatalogue(img, check.File{Name: catalogueName, Data: []byte(tt.catalogue)}, check.Dir{Name: "proto", FS: tt.root})

			if !slices.Equal(got, tt.want) {
				t.Errorf("problems:\n%swant:\n%s", formatProblems(got), formatProblems(tt.want))
			}
		})
	}

	t.Run("a vendor directory with an entry but no revision directory is reported only through the entry", func(t *testing.T) {
		root := treeWith(noVendorTree(), "ergaleia/third_party/antigravity/NOTES.txt")

		got := check.CheckCatalogue(img, check.File{Name: catalogueName, Data: []byte(catalogueText(validEntry()))}, check.Dir{Name: "proto", FS: root})

		requireProblems(t, got, "revision directory proto/"+revisionDir+" does not exist")
		if !strings.HasPrefix(got[0].Where, catalogueName+": entry 1 ") {
			t.Errorf("Where = %q, want the entry", got[0].Where)
		}
	})

	t.Run("ergaleia/third_party that is not a directory cannot be read", func(t *testing.T) {
		root := tree(map[string]string{"ergaleia/third_party": "a file"})

		got := check.CheckCatalogue(img, check.File{Name: catalogueName}, check.Dir{Name: "proto", FS: root})

		requireProblems(t, got, "cannot read")
		if got[0].Where != "proto/ergaleia/third_party" {
			t.Errorf("Where = %q, want proto/ergaleia/third_party", got[0].Where)
		}
	})

	t.Run("a vendor directory that cannot be read is named and the others are still checked", func(t *testing.T) {
		root := failingReadDirFS{
			MapFS: treeWith(revisionTree(), "ergaleia/third_party/codex/v1/step.proto"),
			name:  "ergaleia/third_party/antigravity",
		}

		got := check.CheckCatalogue(img, check.File{Name: catalogueName, Data: []byte(catalogueText(validEntry()))}, check.Dir{Name: "proto", FS: root})

		want := []check.Problem{
			{Where: "proto/ergaleia/third_party/antigravity", What: "cannot read: boom"},
			uncovered("codex/v1"),
		}
		if !slices.Equal(got, want) {
			t.Errorf("problems:\n%swant:\n%s", formatProblems(got), formatProblems(want))
		}
	})
}
