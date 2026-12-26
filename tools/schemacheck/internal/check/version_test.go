package check_test

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

const versionMajorName = "VERSION_MAJOR"

func TestVersionString(t *testing.T) {
	if got, want := (check.Version{Major: 1, Minor: 22, Patch: 303}).String(), "v1.22.303"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestParseTag(t *testing.T) {
	valid := []struct {
		tag  string
		want check.Version
	}{
		{"v0.0.0", check.Version{}},
		{"v1.2.3", check.Version{Major: 1, Minor: 2, Patch: 3}},
		{"v10.20.30", check.Version{Major: 10, Minor: 20, Patch: 30}},
		{"v0.10.0", check.Version{Minor: 10}},
	}
	for _, tt := range valid {
		t.Run(tt.tag, func(t *testing.T) {
			got, err := check.ParseTag(tt.tag)
			if err != nil {
				t.Fatalf("ParseTag(%q): %v", tt.tag, err)
			}
			if got != tt.want {
				t.Errorf("ParseTag(%q) = %v, want %v", tt.tag, got, tt.want)
			}
		})
	}

	invalid := []string{
		"", "1.2.3", "V1.2.3", "v1.2", "v1", "v1.2.3.4", "v01.2.3", "v1.02.3", "v1.2.03",
		"v1.2.3-rc1", "v1.2.3+build", " v1.2.3", "v1.2.3 ", "v1.2.3\n", "v-1.2.3", "v1.2.x",
		"v99999999999999999999.0.0", "refs/tags/v1.2.3",
	}
	for _, tag := range invalid {
		t.Run("invalid "+tag, func(t *testing.T) {
			if _, err := check.ParseTag(tag); err == nil {
				t.Errorf("ParseTag(%q) succeeded, want an error", tag)
			}
		})
	}
}

func TestParseVersionMajor(t *testing.T) {
	valid := map[string]int{"0\n": 0, "1\n": 1, "12\n": 12, "100\n": 100}
	for in, want := range valid {
		t.Run(strings.TrimSpace(in), func(t *testing.T) {
			got, err := check.ParseVersionMajor([]byte(in))
			if err != nil {
				t.Fatalf("ParseVersionMajor(%q): %v", in, err)
			}
			if got != want {
				t.Errorf("ParseVersionMajor(%q) = %d, want %d", in, got, want)
			}
		})
	}

	invalid := []string{
		"", "\n", "1", "1\n\n", "01\n", "00\n", "-1\n", "+1\n", " 1\n", "1 \n", "1\r\n", "a\n",
		"1.0\n", "1\n2\n", "99999999999999999999\n",
	}
	for _, in := range invalid {
		t.Run("invalid "+strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(in), func(t *testing.T) {
			if _, err := check.ParseVersionMajor([]byte(in)); err == nil {
				t.Errorf("ParseVersionMajor(%q) succeeded, want an error", in)
			}
		})
	}
}

func imageFile(t *testing.T, name string, files ...*descriptorpb.FileDescriptorProto) check.File {
	t.Helper()
	return check.File{Name: name, Data: marshalSet(t, files...)}
}

func snapshotOf(t *testing.T, prefix, catalogue string, files ...*descriptorpb.FileDescriptorProto) check.Snapshot {
	t.Helper()
	return check.Snapshot{
		Image:     imageFile(t, prefix+".binpb", files...),
		Catalogue: check.File{Name: prefix + "-catalogue.txtpb", Data: []byte(catalogue)},
	}
}

func defaultFiles() []*descriptorpb.FileDescriptorProto {
	return []*descriptorpb.FileDescriptorProto{catalogueFile(), vendorFile()}
}

func nextVersion(lastTag, major string, breaking bool, base, head check.Snapshot) (string, []check.Problem) {
	return nextVersionWith(lastTag, major, check.Signals{Breaking: breaking}, base, head)
}

func nextVersionWith(lastTag, major string, signals check.Signals, base, head check.Snapshot) (string, []check.Problem) {
	return check.NextVersion(lastTag, check.File{Name: versionMajorName, Data: []byte(major)}, signals, base, head)
}

func requireVersion(t *testing.T, got string, problems []check.Problem, want string) {
	t.Helper()
	requireNoProblems(t, problems)
	if got != want {
		t.Errorf("version = %q, want %q", got, want)
	}
}

func TestNextVersionWithoutAReleaseOrWithARaisedMajorReadsNoSnapshot(t *testing.T) {
	var none check.Snapshot
	tests := []struct {
		name     string
		lastTag  string
		major    string
		breaking bool
		want     string
	}{
		{"first release at major 0", "", "0\n", false, "v0.1.0"},
		{"first release at major 0 with a breaking diff", "", "0\n", true, "v0.1.0"},
		{"first release at major 1", "", "1\n", false, "v1.0.0"},
		{"first release at a higher major", "", "7\n", false, "v7.0.0"},
		{"major raised by one", "v1.4.2", "2\n", false, "v2.0.0"},
		{"major raised by one with a breaking diff", "v1.4.2", "2\n", true, "v2.0.0"},
		{"major raised by several", "v1.4.2", "5\n", false, "v5.0.0"},
		{"major raised from 0", "v0.3.1", "1\n", true, "v1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, problems := nextVersion(tt.lastTag, tt.major, tt.breaking, none, none)
			requireVersion(t, got, problems, tt.want)
		})
	}
}

func TestNextVersionProblemsBeforeTheSnapshots(t *testing.T) {
	var none check.Snapshot

	t.Run("major lowered", func(t *testing.T) {
		got, problems := nextVersion("v2.0.0", "1\n", false, none, none)
		requireProblems(t, problems, "VERSION_MAJOR: holds 1, below the major version 2 of the last tag v2.0.0")
		if got != "" {
			t.Errorf("version = %q, want none on a problem", got)
		}
	})

	t.Run("major lowered to 0", func(t *testing.T) {
		_, problems := nextVersion("v1.0.0", "0\n", false, none, none)
		requireProblems(t, problems, "below the major version 1")
	})

	t.Run("breaking without raising the major", func(t *testing.T) {
		got, problems := nextVersion("v0.3.1", "0\n", true, none, none)
		requireProblems(t, problems, "VERSION_MAJOR: buf breaking reports a breaking change since v0.3.1; a breaking change needs VERSION_MAJOR raised")
		if got != "" {
			t.Errorf("version = %q, want none on a problem", got)
		}
	})

	t.Run("breaking at a major above 0 without raising it", func(t *testing.T) {
		_, problems := nextVersion("v2.1.0", "2\n", true, none, none)
		requireProblems(t, problems, "buf breaking reports a breaking change since v2.1.0")
	})

	t.Run("an unparsable tag", func(t *testing.T) {
		for _, tag := range []string{"1.2.3", "v1.2", "latest"} {
			_, problems := nextVersion(tag, "0\n", false, none, none)
			requireProblems(t, problems, "last tag: ")
		}
	})

	t.Run("an unparsable VERSION_MAJOR with a tag", func(t *testing.T) {
		for _, major := range []string{"", "1", "01\n", "x\n"} {
			_, problems := nextVersion("v1.0.0", major, false, none, none)
			requireProblems(t, problems, "VERSION_MAJOR: ")
		}
	})

	t.Run("an unparsable VERSION_MAJOR without a tag", func(t *testing.T) {
		got, problems := nextVersion("", "x\n", false, none, none)
		requireProblems(t, problems, "VERSION_MAJOR: ")
		if got != "" {
			t.Errorf("version = %q, want none on a problem", got)
		}
	})

	t.Run("VERSION_MAJOR is reported before the tag", func(t *testing.T) {
		_, problems := nextVersion("garbage", "x\n", false, none, none)
		requireProblems(t, problems, "VERSION_MAJOR: ")
	})
}

func TestNextVersionClassifiesTheChange(t *testing.T) {
	const (
		minor = "v0.4.0"
		patch = "v0.3.2"
		none  = "none"
	)
	cat := catalogueText(validEntry())

	otherEntry := validEntry()
	otherEntry.appVersion = "1.6.5"
	changedEntry := validEntry()
	changedEntry.sha = "b" + goodSHA[1:]

	withField := func() *descriptorpb.FileDescriptorProto {
		v := vendorFile()
		v.MessageType[0].Field = append(v.MessageType[0].Field, stringField("added", 2))
		return v
	}
	withComment := func() *descriptorpb.FileDescriptorProto {
		v := vendorFile()
		v.SourceCodeInfo = &descriptorpb.SourceCodeInfo{Location: []*descriptorpb.SourceCodeInfo_Location{{
			Path: []int32{4, 0}, Span: []int32{1, 0, 5}, LeadingComments: proto.String(" A step of a conversation.\n"),
		}}}
		return v
	}
	withUnknown := func() *descriptorpb.FileDescriptorProto {
		v := vendorFile()
		v.ProtoReflect().SetUnknown(unknownVarint(8042, 1))
		return v
	}
	reordered := "entries {\n  source_sha256: \"" + goodSHA + "\"\n  metadata_message: \"" + metadataMessage + "\"\n  step_message: \"" + stepMessage +
		"\"\n  schema_revision: \"v1_6_4\"\n  app_version: \"1.6.4\"\n  vendor: \"antigravity\"\n}\n"

	renamedFile := vendorFile()
	renamedFile.Name = proto.String(revisionDir + "/renamed.proto")
	removedMessage := vendorFile()
	removedMessage.MessageType = removedMessage.MessageType[:1]
	renamedField := vendorFile()
	renamedField.MessageType[0].Field[0].Name = proto.String("identifier")

	tests := []struct {
		name        string
		baseFiles   []*descriptorpb.FileDescriptorProto
		headFiles   []*descriptorpb.FileDescriptorProto
		baseCat     string
		headCat     string
		wantVersion string
	}{
		{name: "identical", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: cat, headCat: cat, wantVersion: none},
		{name: "a field added", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), withField()}, baseCat: cat, headCat: cat, wantVersion: minor},
		{name: "a field removed", baseFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), withField()}, headFiles: defaultFiles(), baseCat: cat, headCat: cat, wantVersion: minor},
		{name: "a field renamed", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), renamedField}, baseCat: cat, headCat: cat, wantVersion: minor},
		{name: "a message removed", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), removedMessage}, baseCat: cat, headCat: cat, wantVersion: minor},
		{name: "only a comment changed", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), withComment()}, baseCat: cat, headCat: cat, wantVersion: patch},
		{name: "a comment removed", baseFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), withComment()}, headFiles: defaultFiles(), baseCat: cat, headCat: cat, wantVersion: patch},
		{name: "only a file-level unknown field changed", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), withUnknown()}, baseCat: cat, headCat: cat, wantVersion: patch},
		{name: "a comment and an unknown field changed", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), func() *descriptorpb.FileDescriptorProto {
			v := withComment()
			v.ProtoReflect().SetUnknown(unknownVarint(8042, 1))
			return v
		}()}, baseCat: cat, headCat: cat, wantVersion: patch},
		{name: "file order in the image", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{vendorFile(), catalogueFile()}, baseCat: cat, headCat: cat, wantVersion: none},
		{name: "a file added", baseFiles: []*descriptorpb.FileDescriptorProto{catalogueFile()}, headFiles: defaultFiles(), baseCat: "", headCat: "", wantVersion: minor},
		{name: "a file removed", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile()}, baseCat: "", headCat: "", wantVersion: minor},
		{name: "a file renamed with the file count unchanged", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), renamedFile}, baseCat: cat, headCat: cat, wantVersion: minor},
		{name: "a catalogue entry added", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: cat, headCat: catalogueText(validEntry(), otherEntry), wantVersion: minor},
		{name: "a catalogue entry removed", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: catalogueText(validEntry(), otherEntry), headCat: cat, wantVersion: minor},
		{name: "a catalogue entry changed", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: cat, headCat: catalogueText(changedEntry), wantVersion: minor},
		{name: "catalogue entries reordered", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: catalogueText(validEntry(), otherEntry), headCat: catalogueText(otherEntry, validEntry()), wantVersion: minor},
		{name: "a catalogue whitespace change", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: cat, headCat: cat + "\n\n", wantVersion: patch},
		{name: "a catalogue comment added", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: cat, headCat: "# the catalogue\n" + cat, wantVersion: patch},
		{name: "catalogue fields reordered within an entry", baseFiles: defaultFiles(), headFiles: defaultFiles(), baseCat: cat, headCat: reordered, wantVersion: patch},
		{
			name:      "a contract change together with a comment and a catalogue whitespace change",
			baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), func() *descriptorpb.FileDescriptorProto {
				v := withField()
				v.SourceCodeInfo = withComment().SourceCodeInfo
				return v
			}()}, baseCat: cat, headCat: cat + "\n", wantVersion: minor,
		},
		{name: "a comment together with a catalogue entry change", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), withComment()}, baseCat: cat, headCat: catalogueText(changedEntry), wantVersion: minor},
		{name: "a field added together with a catalogue whitespace change", baseFiles: defaultFiles(), headFiles: []*descriptorpb.FileDescriptorProto{catalogueFile(), withField()}, baseCat: cat, headCat: cat + "\n", wantVersion: minor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := snapshotOf(t, "base", tt.baseCat, tt.baseFiles...)
			head := snapshotOf(t, "head", tt.headCat, tt.headFiles...)

			got, problems := nextVersion("v0.3.1", "0\n", false, base, head)

			requireVersion(t, got, problems, tt.wantVersion)
		})
	}
}

func TestNextVersionBumpsOnlyTheLowerParts(t *testing.T) {
	cat := catalogueText(validEntry())
	base := snapshotOf(t, "base", cat, defaultFiles()...)
	added := vendorFile()
	added.MessageType[0].Field = append(added.MessageType[0].Field, stringField("added", 2))
	headMinor := snapshotOf(t, "head", cat, catalogueFile(), added)
	headPatch := snapshotOf(t, "head", cat+"\n", defaultFiles()...)

	got, problems := nextVersion("v2.7.9", "2\n", false, base, headMinor)
	requireVersion(t, got, problems, "v2.8.0")

	got, problems = nextVersion("v2.7.9", "2\n", false, base, headPatch)
	requireVersion(t, got, problems, "v2.7.10")

	got, problems = nextVersion("v0.0.0", "0\n", false, base, headMinor)
	requireVersion(t, got, problems, "v0.1.0")

	got, problems = nextVersion("v0.0.0", "0\n", false, base, headPatch)
	requireVersion(t, got, problems, "v0.0.1")
}

func TestNextVersionGenerationChanged(t *testing.T) {
	var none check.Snapshot
	generation := check.Signals{GenerationChanged: true}
	cat := catalogueText(validEntry())
	base := snapshotOf(t, "base", cat, defaultFiles()...)
	identical := snapshotOf(t, "head", cat, defaultFiles()...)
	added := vendorFile()
	added.MessageType[0].Field = append(added.MessageType[0].Field, stringField("added", 2))
	contractChange := snapshotOf(t, "head", cat, catalogueFile(), added)
	whitespaceChange := snapshotOf(t, "head", cat+"\n", defaultFiles()...)

	t.Run("identical snapshots release nothing without the signal", func(t *testing.T) {
		got, problems := nextVersion("v1.4.2", "1\n", false, base, identical)
		requireVersion(t, got, problems, "none")
	})

	t.Run("identical snapshots give the next patch with the signal", func(t *testing.T) {
		got, problems := nextVersionWith("v1.4.2", "1\n", generation, base, identical)
		requireVersion(t, got, problems, "v1.4.3")
	})

	t.Run("a contract change still gives the next minor", func(t *testing.T) {
		got, problems := nextVersionWith("v1.4.2", "1\n", generation, base, contractChange)
		requireVersion(t, got, problems, "v1.5.0")
	})

	t.Run("a patch-level change gives one patch bump, not two", func(t *testing.T) {
		got, problems := nextVersionWith("v1.4.2", "1\n", generation, base, whitespaceChange)
		requireVersion(t, got, problems, "v1.4.3")
	})

	t.Run("with no last tag the signal changes nothing", func(t *testing.T) {
		for major, want := range map[string]string{"0\n": "v0.1.0", "1\n": "v1.0.0", "3\n": "v3.0.0"} {
			got, problems := nextVersionWith("", major, generation, none, none)
			requireVersion(t, got, problems, want)
		}
	})

	t.Run("with a raised major the signal changes nothing and no snapshot is read", func(t *testing.T) {
		got, problems := nextVersionWith("v1.4.2", "2\n", generation, none, none)
		requireVersion(t, got, problems, "v2.0.0")
	})

	t.Run("a breaking change is still refused", func(t *testing.T) {
		got, problems := nextVersionWith("v1.4.2", "1\n", check.Signals{Breaking: true, GenerationChanged: true}, base, identical)

		requireProblems(t, problems, "VERSION_MAJOR: buf breaking reports a breaking change since v1.4.2; a breaking change needs VERSION_MAJOR raised")
		if got != "" {
			t.Errorf("version = %q, want none on a problem", got)
		}
	})

	t.Run("a lowered major is still refused", func(t *testing.T) {
		_, problems := nextVersionWith("v2.0.0", "1\n", generation, none, none)

		requireProblems(t, problems, "below the major version 2")
	})

	t.Run("an unreadable snapshot is still a problem", func(t *testing.T) {
		bad := check.Snapshot{
			Image:     check.File{Name: "bad.binpb", Data: []byte{0xff, 0xff, 0xff}},
			Catalogue: check.File{Name: "bad-catalogue.txtpb", Data: []byte(cat)},
		}

		got, problems := nextVersionWith("v1.4.2", "1\n", generation, bad, identical)

		requireProblems(t, problems, "bad.binpb: decoding a binary FileDescriptorSet")
		if got != "" {
			t.Errorf("version = %q, want none on a problem", got)
		}
	})
}

func TestNextVersionUnreadableSnapshots(t *testing.T) {
	cat := catalogueText(validEntry())
	good := snapshotOf(t, "good", cat, defaultFiles()...)
	badImage := check.Snapshot{
		Image:     check.File{Name: "bad.binpb", Data: []byte{0xff, 0xff, 0xff}},
		Catalogue: check.File{Name: "bad-catalogue.txtpb", Data: []byte(cat)},
	}
	noCatalogueMessage := snapshotOf(t, "nocat", cat, vendorFile())
	unresolved := func() check.Snapshot {
		f := vendorFile()
		f.Dependency = []string{"ergaleia/missing.proto"}
		return snapshotOf(t, "unresolved", cat, catalogueFile(), f)
	}()

	t.Run("the base image is not a protobuf", func(t *testing.T) {
		got, problems := nextVersion("v0.3.1", "0\n", false, badImage, good)
		requireProblems(t, problems, "bad.binpb: ")
		if got != "" {
			t.Errorf("version = %q, want none on a problem", got)
		}
	})

	t.Run("the head image is not a protobuf", func(t *testing.T) {
		_, problems := nextVersion("v0.3.1", "0\n", false, good, badImage)
		requireProblems(t, problems, "bad.binpb: ")
	})

	t.Run("both images are not protobufs", func(t *testing.T) {
		head := badImage
		head.Image.Name = "head-bad.binpb"
		_, problems := nextVersion("v0.3.1", "0\n", false, badImage, head)
		requireProblems(t, problems, "bad.binpb: ", "head-bad.binpb: ")
	})

	t.Run("the base image holds no files", func(t *testing.T) {
		empty := check.Snapshot{Image: check.File{Name: "empty.binpb"}, Catalogue: good.Catalogue}
		_, problems := nextVersion("v0.3.1", "0\n", false, empty, good)
		requireProblems(t, problems, "empty.binpb: ")
	})

	t.Run("the head image has no Catalogue message", func(t *testing.T) {
		_, problems := nextVersion("v0.3.1", "0\n", false, good, noCatalogueMessage)
		requireProblems(t, problems, "nocat.binpb: message ergaleia.schemacatalogue.v1.Catalogue is not in the image")
	})

	t.Run("the head image does not build", func(t *testing.T) {
		_, problems := nextVersion("v0.3.1", "0\n", false, good, unresolved)
		requireProblems(t, problems, "unresolved.binpb: building descriptors")
	})

	t.Run("the base catalogue holds a field the head image lacks", func(t *testing.T) {
		base := snapshotOf(t, "base", cat+"bogus: \"x\"\n", defaultFiles()...)
		_, problems := nextVersion("v0.3.1", "0\n", false, base, good)
		requireProblems(t, problems, "base-catalogue.txtpb: does not parse as ergaleia.schemacatalogue.v1.Catalogue of good.binpb")
	})

	t.Run("the head catalogue does not parse", func(t *testing.T) {
		head := snapshotOf(t, "head", "entries {", defaultFiles()...)
		_, problems := nextVersion("v0.3.1", "0\n", false, good, head)
		requireProblems(t, problems, "head-catalogue.txtpb: does not parse as ergaleia.schemacatalogue.v1.Catalogue")
	})

	t.Run("neither catalogue parses", func(t *testing.T) {
		base := snapshotOf(t, "base", "entries {", defaultFiles()...)
		head := snapshotOf(t, "head", "entries {", defaultFiles()...)
		_, problems := nextVersion("v0.3.1", "0\n", false, base, head)
		requireProblems(t, problems, "base-catalogue.txtpb: ", "head-catalogue.txtpb: ")
	})
}
