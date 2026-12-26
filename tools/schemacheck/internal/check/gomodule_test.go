package check_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

const (
	moduleBase     = "github.com/abrosimov/ergaleia-proto"
	protobufPath   = "google.golang.org/protobuf"
	antigravityDir = "ergaleia/third_party/antigravity"
	revisionOne    = antigravityDir + "/v1_6_4"
	revisionTwo    = antigravityDir + "/v2_0_0"
	timestampPath  = "google/protobuf/timestamp.proto"
	excludedPath   = "proto/ergaleia/third_party/antigravity"
	toolModName    = "go.mod of schemacheck"
	templateName   = "buf.gen.go.yaml"
)

const toolGoMod = `module github.com/abrosimov/ergaleia-proto/tools/schemacheck

go 1.27.5

toolchain go1.27.6

require (
	go.yaml.in/yaml/v3 v3.0.5
	golang.org/x/mod v0.44.0
	google.golang.org/protobuf v1.36.12
)

replace golang.org/x/mod => ../mod
`

func TestModulePath(t *testing.T) {
	tests := []struct {
		version check.Version
		want    string
	}{
		{check.Version{Major: 0, Minor: 1}, moduleBase},
		{check.Version{Major: 0, Minor: 4, Patch: 2}, moduleBase},
		{check.Version{Major: 1}, moduleBase},
		{check.Version{Major: 1, Minor: 9, Patch: 9}, moduleBase},
		{check.Version{Major: 2}, moduleBase + "/v2"},
		{check.Version{Major: 3, Minor: 1}, moduleBase + "/v3"},
		{check.Version{Major: 10, Minor: 1}, moduleBase + "/v10"},
	}
	for _, tt := range tests {
		t.Run(tt.version.String(), func(t *testing.T) {
			if got := check.ModulePath(tt.version); got != tt.want {
				t.Errorf("ModulePath(%s) = %q, want %q", tt.version, got, tt.want)
			}
		})
	}
}

type generationTemplate struct {
	Version string `yaml:"version"`
	Managed struct {
		Enabled  bool `yaml:"enabled"`
		Override []struct {
			FileOption string `yaml:"file_option"`
			Value      string `yaml:"value"`
		} `yaml:"override"`
	} `yaml:"managed"`
	Plugins []struct {
		Remote string   `yaml:"remote"`
		Out    string   `yaml:"out"`
		Opt    []string `yaml:"opt"`
	} `yaml:"plugins"`
	Inputs []struct {
		Directory    string   `yaml:"directory"`
		ExcludePaths []string `yaml:"exclude_paths"`
	} `yaml:"inputs"`
}

func decodeTemplate(t *testing.T, data []byte) generationTemplate {
	t.Helper()
	var tmpl generationTemplate
	if err := yaml.Unmarshal(data, &tmpl); err != nil {
		t.Fatalf("the output is not YAML: %v\n%s", err, data)
	}
	return tmpl
}

func repositoryTemplate(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../../buf.gen.go.yaml")
	if err != nil {
		t.Fatalf("reading the repository's Go generation template: %v", err)
	}
	return data
}

func goTemplateOf(data, version, out string) ([]byte, []check.Problem) {
	return check.GoTemplate(check.File{Name: templateName, Data: []byte(data)}, version, out)
}

func requireOneProblem(t *testing.T, got []check.Problem, where, what string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %d problems, want 1\n%s", len(got), formatProblems(got))
	}
	if got[0].Where != where || !strings.Contains(got[0].What, what) {
		t.Errorf("problem = %q, want Where %q and What containing %q", got[0].String(), where, what)
	}
}

func requireProblemsInAnyOrder(t *testing.T, got []check.Problem, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d problems, want %d\n%s", len(got), len(want), formatProblems(got))
	}
	for _, w := range want {
		if !slices.ContainsFunc(got, func(p check.Problem) bool { return strings.Contains(p.String(), w) }) {
			t.Errorf("no problem contains %q\n%s", w, formatProblems(got))
		}
	}
}

func TestGoTemplate(t *testing.T) {
	t.Run("the repository template at v0.4.0 keeps the prefix and sets only out", func(t *testing.T) {
		source := repositoryTemplate(t)
		before := decodeTemplate(t, source)

		got, problems := check.GoTemplate(check.File{Name: templateName, Data: source}, "v0.4.0", "X")

		requireNoProblems(t, problems)
		after := decodeTemplate(t, got)
		if len(after.Managed.Override) != 1 || after.Managed.Override[0].FileOption != "go_package_prefix" ||
			after.Managed.Override[0].Value != moduleBase || before.Managed.Override[0].Value != moduleBase {
			t.Errorf("managed.override = %+v, want go_package_prefix %q", after.Managed.Override, moduleBase)
		}
		if len(after.Plugins) != len(before.Plugins) || len(after.Plugins) == 0 {
			t.Fatalf("plugins = %+v, want the %d of the template", after.Plugins, len(before.Plugins))
		}
		for i, p := range after.Plugins {
			if p.Out != "X" || p.Remote != before.Plugins[i].Remote || !slices.Equal(p.Opt, before.Plugins[i].Opt) {
				t.Errorf("plugin %d = %+v, want only out changed from %+v", i+1, p, before.Plugins[i])
			}
		}
		if len(after.Inputs) != 1 || after.Inputs[0].Directory != "proto" || !slices.Equal(after.Inputs[0].ExcludePaths, []string{excludedPath}) {
			t.Errorf("inputs = %+v, want proto excluding %s exactly once", after.Inputs, excludedPath)
		}
		if after.Version != "v2" || !after.Managed.Enabled {
			t.Errorf("version = %q, managed.enabled = %v", after.Version, after.Managed.Enabled)
		}
	})

	t.Run("the repository template keeps its comments", func(t *testing.T) {
		got, problems := check.GoTemplate(check.File{Name: templateName, Data: repositoryTemplate(t)}, "v0.4.0", "X")

		requireNoProblems(t, problems)
		for _, comment := range []string{"# No .proto file declares go_package", "# Go generated from the Antigravity revisions does not compile"} {
			if !strings.Contains(string(got), comment) {
				t.Errorf("output lacks the comment %q:\n%s", comment, got)
			}
		}
	})

	t.Run("a major of 2 or more suffixes the prefix", func(t *testing.T) {
		tests := map[string]string{
			"v0.4.0":  moduleBase,
			"v1.0.0":  moduleBase,
			"v2.0.0":  moduleBase + "/v2",
			"v3.1.0":  moduleBase + "/v3",
			"v12.0.1": moduleBase + "/v12",
		}
		for version, want := range tests {
			got, problems := check.GoTemplate(check.File{Name: templateName, Data: repositoryTemplate(t)}, version, "X")

			requireNoProblems(t, problems)
			if prefix := decodeTemplate(t, got).Managed.Override[0].Value; prefix != want {
				t.Errorf("%s: go_package_prefix = %q, want %q", version, prefix, want)
			}
		}
	})

	t.Run("every plugin gets out and every go_package_prefix override the prefix", func(t *testing.T) {
		got, problems := goTemplateOf(`version: v2
managed:
  enabled: true
  override:
    - file_option: java_package_prefix
      value: com.example
    - file_option: go_package_prefix
      value: example.com/old
    - file_option: go_package_prefix
      value: example.com/older
plugins:
  - remote: buf.build/protocolbuffers/go
    out: first
  - local: protoc-gen-other
    out: second
inputs:
  - directory: proto
`, "v2.0.0", "gen")

		requireNoProblems(t, problems)
		tmpl := decodeTemplate(t, got)
		wantValues := []string{"com.example", moduleBase + "/v2", moduleBase + "/v2"}
		for i, o := range tmpl.Managed.Override {
			if o.Value != wantValues[i] {
				t.Errorf("override %d (%s) = %q, want %q", i+1, o.FileOption, o.Value, wantValues[i])
			}
		}
		for i, p := range tmpl.Plugins {
			if p.Out != "gen" {
				t.Errorf("plugin %d out = %q, want gen", i+1, p.Out)
			}
		}
	})

	t.Run("a template without inputs gets the root directory with the exclusion", func(t *testing.T) {
		got, problems := goTemplateOf(`version: v2
managed:
  override:
    - file_option: go_package_prefix
      value: example.com/old
plugins:
  - remote: buf.build/protocolbuffers/go
    out: .
`, "v0.4.0", "X")

		requireNoProblems(t, problems)
		inputs := decodeTemplate(t, got).Inputs
		if len(inputs) != 1 || inputs[0].Directory != "." || !slices.Equal(inputs[0].ExcludePaths, []string{excludedPath}) {
			t.Errorf("inputs = %+v, want directory . excluding %s", inputs, excludedPath)
		}
	})

	t.Run("an input lacking the exclusion gets it appended and the others are kept", func(t *testing.T) {
		got, problems := goTemplateOf(`version: v2
managed:
  override:
    - file_option: go_package_prefix
      value: example.com/old
plugins:
  - remote: buf.build/protocolbuffers/go
    out: .
inputs:
  - directory: a
    exclude_paths:
      - a/keep
  - directory: b
  - directory: c
    exclude_paths:
      - `+excludedPath+`
      - c/keep
`, "v0.4.0", "X")

		requireNoProblems(t, problems)
		inputs := decodeTemplate(t, got).Inputs
		want := [][]string{{"a/keep", excludedPath}, {excludedPath}, {excludedPath, "c/keep"}}
		if len(inputs) != 3 {
			t.Fatalf("inputs = %+v, want 3", inputs)
		}
		for i, input := range inputs {
			if !slices.Equal(input.ExcludePaths, want[i]) {
				t.Errorf("input %d (%s) exclude_paths = %v, want %v", i+1, input.Directory, input.ExcludePaths, want[i])
			}
		}
	})

	t.Run("feeding the output back changes nothing", func(t *testing.T) {
		first, problems := check.GoTemplate(check.File{Name: templateName, Data: repositoryTemplate(t)}, "v2.3.0", "X")
		requireNoProblems(t, problems)

		second, problems := check.GoTemplate(check.File{Name: templateName, Data: first}, "v2.3.0", "X")

		requireNoProblems(t, problems)
		if !bytes.Equal(first, second) {
			t.Errorf("second pass differs:\nfirst:\n%s\nsecond:\n%s", first, second)
		}
	})

	t.Run("an out that is not a plain YAML scalar survives as the same string", func(t *testing.T) {
		for _, out := range []string{"a: b #c", "- x", "", "'quoted'", "multi\nline", "true", "123"} {
			got, problems := check.GoTemplate(check.File{Name: templateName, Data: repositoryTemplate(t)}, "v0.4.0", out)

			requireNoProblems(t, problems)
			if gotOut := decodeTemplate(t, got).Plugins[0].Out; gotOut != out {
				t.Errorf("out %q came back as %q", out, gotOut)
			}
		}
	})

	t.Run("a template that is refused is named and no template is returned", func(t *testing.T) {
		const valid = `managed:
  override:
    - file_option: go_package_prefix
      value: example.com/old
plugins:
  - remote: buf.build/protocolbuffers/go
    out: .
inputs:
  - directory: proto
`
		const versionV2 = "version: v2\n"
		tests := []struct {
			name     string
			template string
			want     string
		}{
			{"version v1", "version: v1\n" + valid, "is not a buf generation template of version v2"},
			{"no version", valid, "is not a buf generation template of version v2"},
			{"a version that is a list", "version: [v2]\n" + valid, "is not a buf generation template of version v2"},
			{"no managed", versionV2 + "plugins:\n  - remote: r\n    out: .\n", "has no managed.override list"},
			{"managed.override a mapping", versionV2 + "managed:\n  override:\n    file_option: go_package_prefix\n", "has no managed.override list"},
			{"managed.override empty", versionV2 + "managed:\n  override: []\n", "has no managed.override of go_package_prefix"},
			{
				"no go_package_prefix override",
				versionV2 + "managed:\n  override:\n    - file_option: java_package_prefix\n      value: x\nplugins:\n  - remote: r\n    out: .\n",
				"has no managed.override of go_package_prefix",
			},
			{
				"a go_package_prefix without a value",
				versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\nplugins:\n  - remote: r\n    out: .\n",
				"managed.override go_package_prefix has no scalar value",
			},
			{
				"a go_package_prefix whose value is a list",
				versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\n      value: [a]\nplugins:\n  - remote: r\n    out: .\n",
				"managed.override go_package_prefix has no scalar value",
			},
			{"no plugins", versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\n      value: x\n", "has no plugins"},
			{
				"empty plugins",
				versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\n      value: x\nplugins: []\n",
				"has no plugins",
			},
			{
				"plugins that is a scalar",
				versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\n      value: x\nplugins: go\n",
				"has no plugins",
			},
			{
				"the first plugin without out",
				versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\n      value: x\nplugins:\n  - remote: r\n",
				"plugin 1 has no scalar out",
			},
			{
				"the second plugin without out",
				versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\n      value: x\nplugins:\n  - remote: r\n    out: .\n  - remote: s\n",
				"plugin 2 has no scalar out",
			},
			{
				"a plugin whose out is a list",
				versionV2 + "managed:\n  override:\n    - file_option: go_package_prefix\n      value: x\nplugins:\n  - remote: r\n    out: [a]\n",
				"plugin 1 has no scalar out",
			},
			{"inputs empty", strings.TrimSuffix(versionV2+valid, "inputs:\n  - directory: proto\n") + "inputs: []\n", "inputs is not a non-empty list"},
			{"inputs a scalar", strings.TrimSuffix(versionV2+valid, "inputs:\n  - directory: proto\n") + "inputs: proto\n", "inputs is not a non-empty list"},
			{"inputs null", strings.TrimSuffix(versionV2+valid, "inputs:\n  - directory: proto\n") + "inputs:\n", "inputs is not a non-empty list"},
			{"an input that is a scalar", strings.TrimSuffix(versionV2+valid, "  - directory: proto\n") + "  - proto\n", "input 1 is not a mapping"},
			{
				"exclude_paths that is a scalar",
				strings.TrimSuffix(versionV2+valid, "\n") + "\n    exclude_paths: proto/x\n",
				"input 1: exclude_paths is not a list",
			},
			{"a top-level list", "- version: v2\n", "is not a YAML mapping"},
			{"an empty file", "", "is not a YAML mapping"},
			{"a top-level scalar", "v2\n", "is not a YAML mapping"},
			{"invalid YAML", "version: v2\nplugins: [unclosed\n", "does not parse as YAML"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, problems := goTemplateOf(tt.template, "v0.4.0", "X")

				requireOneProblem(t, problems, templateName, tt.want)
				if got != nil {
					t.Errorf("returned %q alongside a problem", got)
				}
			})
		}
	})

	t.Run("a version that is not a tag is the only problem, even for a broken template", func(t *testing.T) {
		for _, version := range []string{"", "latest", "0.4.0", "v1", "v1.2", "v1.2.3-rc1", "v01.2.3", "v1.2.3\n"} {
			got, problems := goTemplateOf("not: a template: [", version, "X")

			requireOneProblem(t, problems, "version", "is not of the form vMAJOR.MINOR.PATCH")
			if got != nil {
				t.Errorf("version %q: returned %q alongside a problem", version, got)
			}
		}
	})
}

func gmCatalogueText() string {
	return "# proto-file: ergaleia/schemacatalogue/v1/catalogue.proto\n# proto-message: ergaleia.schemacatalogue.v1.Catalogue\n\n" +
		catalogueText(validEntry()) + "\n\n"
}

func messageField(name string, number int32, typeName string) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:     proto.String(name),
		Number:   proto.Int32(number),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
		TypeName: proto.String(typeName),
	}
}

func timestampFile() *descriptorpb.FileDescriptorProto {
	return protodesc.ToFileDescriptorProto(timestamppb.File_google_protobuf_timestamp_proto)
}

// revisionFiles returns a step.proto that imports third_party/types.proto, which imports the
// well-known timestamp.
func revisionFiles(dir, pkg string) (step, types *descriptorpb.FileDescriptorProto) {
	types = protoFile(dir+"/third_party/types.proto", pkg, message{"Types", []string{"id"}})
	types.Dependency = []string{timestampPath}
	types.MessageType[0].Field = append(types.MessageType[0].Field, messageField("at", 2, ".google.protobuf.Timestamp"))
	step = protoFile(dir+"/step.proto", pkg, message{"Step", []string{"id"}}, message{"Metadata", []string{"id"}})
	step.Dependency = []string{types.GetName()}
	step.MessageType[0].Field = append(step.MessageType[0].Field, messageField("types", 2, "."+pkg+".Types"))
	return step, types
}

func withSourceInfoAndUnknown(f *descriptorpb.FileDescriptorProto) *descriptorpb.FileDescriptorProto {
	c := proto.CloneOf(f)
	c.SourceCodeInfo = &descriptorpb.SourceCodeInfo{Location: []*descriptorpb.SourceCodeInfo_Location{{Path: []int32{4, 0}, Span: []int32{0, 0, 1}}}}
	c.ProtoReflect().SetUnknown(protoreflect.RawFields(unknownVarint(8042, 1)))
	return c
}

type moduleFixture struct {
	inputs check.GoModuleInputs
	plain  map[string]*descriptorpb.FileDescriptorProto
}

// newModuleFixture holds an image with the catalogue, two Antigravity revisions that share a
// well-known dependency, and a transcript file outside both; the dependents are listed before
// their dependencies, and every file carries source info and an unknown field.
func newModuleFixture(t *testing.T) moduleFixture {
	t.Helper()
	step1, types1 := revisionFiles(revisionOne, "antigravity.v1_6_4")
	step2, types2 := revisionFiles(revisionTwo, "antigravity.v2_0_0")
	plain := map[string]*descriptorpb.FileDescriptorProto{}
	var decorated []*descriptorpb.FileDescriptorProto
	for _, f := range []*descriptorpb.FileDescriptorProto{
		catalogueFile(),
		step1, types1, step2, types2,
		protoFile("ergaleia/transcript/v1/transcript.proto", "ergaleia.transcript.v1", message{"Transcript", []string{"id"}}),
		timestampFile(),
	} {
		plain[f.GetName()] = f
		decorated = append(decorated, withSourceInfoAndUnknown(f))
	}
	return moduleFixture{
		plain: plain,
		inputs: check.GoModuleInputs{
			Version: "v0.4.0",
			Generated: check.Dir{Name: "generated", FS: tree(map[string]string{
				"ergaleia/x/v1/x.pb.go":                       "package xv1\n",
				"ergaleia/schemacatalogue/v1/catalogue.pb.go": "package schemacataloguev1\n",
			})},
			Sources: check.Dir{Name: "release/go", FS: tree(map[string]string{
				"ergaleia/schemacatalogue/v1/load.go":           "package schemacataloguev1\n\n// Load\n",
				"ergaleia/third_party/antigravity/revisions.go": "package antigravity\n",
			})},
			Image:     imageFile(t, "head.binpb", decorated...),
			Catalogue: check.File{Name: "catalogue.txtpb", Data: []byte(gmCatalogueText())},
			ToolGoMod: check.File{Name: toolModName, Data: []byte(toolGoMod)},
		},
	}
}

func filesByPath(files []check.File) map[string][]byte {
	m := make(map[string][]byte, len(files))
	for _, f := range files {
		m[f.Name] = f.Data
	}
	return m
}

func namesOf(files []check.File) []string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.Name
	}
	return names
}

func decodeSet(t *testing.T, data []byte) *descriptorpb.FileDescriptorSet {
	t.Helper()
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(data, &set); err != nil {
		t.Fatalf("decoding a revision: %v", err)
	}
	return &set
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

func requireDependenciesFirst(t *testing.T, set *descriptorpb.FileDescriptorSet) {
	t.Helper()
	seen := map[string]bool{}
	for _, f := range set.GetFile() {
		for _, dep := range f.GetDependency() {
			if !seen[dep] {
				t.Errorf("%s comes before its dependency %s", f.GetName(), dep)
			}
		}
		seen[f.GetName()] = true
	}
}

func fileNames(set *descriptorpb.FileDescriptorSet) []string {
	var names []string
	for _, f := range set.GetFile() {
		names = append(names, f.GetName())
	}
	return names
}

func TestAssembleGoModule(t *testing.T) {
	t.Run("every input is written at its path, sorted", func(t *testing.T) {
		fx := newModuleFixture(t)

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		want := []string{
			"ergaleia/schemacatalogue/v1/catalogue.pb.go",
			"ergaleia/schemacatalogue/v1/catalogue.txtpb",
			"ergaleia/schemacatalogue/v1/load.go",
			"ergaleia/third_party/antigravity/revisions.go",
			"ergaleia/third_party/antigravity/revisions/v1_6_4.binpb",
			"ergaleia/third_party/antigravity/revisions/v2_0_0.binpb",
			"ergaleia/x/v1/x.pb.go",
			"go.mod",
		}
		if got := namesOf(files); !slices.Equal(got, want) {
			t.Fatalf("files = %v, want %v", got, want)
		}
		byPath := filesByPath(files)
		for path, want := range map[string]string{
			"ergaleia/x/v1/x.pb.go":                         "package xv1\n",
			"ergaleia/schemacatalogue/v1/catalogue.pb.go":   "package schemacataloguev1\n",
			"ergaleia/schemacatalogue/v1/load.go":           "package schemacataloguev1\n\n// Load\n",
			"ergaleia/third_party/antigravity/revisions.go": "package antigravity\n",
		} {
			if string(byPath[path]) != want {
				t.Errorf("%s = %q, want %q", path, byPath[path], want)
			}
		}
	})

	t.Run("the catalogue is written byte for byte, comments and spacing included", func(t *testing.T) {
		fx := newModuleFixture(t)

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		if got := filesByPath(files)["ergaleia/schemacatalogue/v1/catalogue.txtpb"]; !bytes.Equal(got, fx.inputs.Catalogue.Data) {
			t.Errorf("catalogue.txtpb = %q, want %q", got, fx.inputs.Catalogue.Data)
		}
	})

	t.Run("each revision holds its own files and their dependencies, dependencies first", func(t *testing.T) {
		fx := newModuleFixture(t)

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		byPath := filesByPath(files)
		wantNames := map[string][]string{
			"v1_6_4": {timestampPath, revisionOne + "/third_party/types.proto", revisionOne + "/step.proto"},
			"v2_0_0": {timestampPath, revisionTwo + "/third_party/types.proto", revisionTwo + "/step.proto"},
		}
		for revision, want := range wantNames {
			set := decodeSet(t, byPath[antigravityDir+"/revisions/"+revision+".binpb"])
			if got := fileNames(set); !slices.Equal(got, want) {
				t.Errorf("revision %s holds %v, want %v", revision, got, want)
			}
			requireDependenciesFirst(t, set)
			if _, err := protodesc.NewFiles(set); err != nil {
				t.Errorf("revision %s is not accepted by protodesc.NewFiles: %v", revision, err)
			}
			for _, f := range set.GetFile() {
				if !proto.Equal(f, fx.plain[f.GetName()]) {
					t.Errorf("revision %s: %s differs from the image's file without source info and unknown fields", revision, f.GetName())
				}
			}
		}
	})

	t.Run("a revision carries no source info and no unknown fields although the image does", func(t *testing.T) {
		fx := newModuleFixture(t)
		image := decodeSet(t, fx.inputs.Image.Data)
		for _, f := range image.GetFile() {
			if f.GetSourceCodeInfo() == nil || len(f.ProtoReflect().GetUnknown()) == 0 {
				t.Fatalf("precondition: %s of the image lacks source info or an unknown field", f.GetName())
			}
		}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		for _, revision := range []string{"v1_6_4", "v2_0_0"} {
			set := decodeSet(t, filesByPath(files)[antigravityDir+"/revisions/"+revision+".binpb"])
			for _, f := range set.GetFile() {
				if f.SourceCodeInfo != nil {
					t.Errorf("revision %s: %s keeps its source info", revision, f.GetName())
				}
				if hasUnknown(f.ProtoReflect()) {
					t.Errorf("revision %s: %s keeps unknown fields", revision, f.GetName())
				}
			}
		}
	})

	t.Run("an unknown field in message and field options is a custom option value and survives, a file-level one does not", func(t *testing.T) {
		fx := newModuleFixture(t)
		messageOption := unknownVarint(50001, 7)
		fieldOption := unknownVarint(50002, 9)
		set := decodeSet(t, fx.inputs.Image.Data)
		for _, f := range set.GetFile() {
			if f.GetName() != revisionOne+"/step.proto" {
				continue
			}
			f.MessageType[0].Options = &descriptorpb.MessageOptions{}
			f.MessageType[0].Options.ProtoReflect().SetUnknown(protoreflect.RawFields(messageOption))
			f.MessageType[0].Field[0].Options = &descriptorpb.FieldOptions{}
			f.MessageType[0].Field[0].Options.ProtoReflect().SetUnknown(protoreflect.RawFields(fieldOption))
			if len(f.ProtoReflect().GetUnknown()) == 0 {
				t.Fatal("precondition: the file carries no file-level unknown field")
			}
		}
		data, err := proto.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		fx.inputs.Image.Data = data

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		revision := decodeSet(t, filesByPath(files)[antigravityDir+"/revisions/v1_6_4.binpb"])
		var step *descriptorpb.FileDescriptorProto
		for _, f := range revision.GetFile() {
			if f.GetName() == revisionOne+"/step.proto" {
				step = f
			}
		}
		if step == nil {
			t.Fatalf("revision lacks step.proto: %v", fileNames(revision))
		}
		if got := step.GetMessageType()[0].GetOptions().ProtoReflect().GetUnknown(); !bytes.Equal(got, messageOption) {
			t.Errorf("message options unknown = %v, want %v", got, messageOption)
		}
		if got := step.GetMessageType()[0].GetField()[0].GetOptions().ProtoReflect().GetUnknown(); !bytes.Equal(got, fieldOption) {
			t.Errorf("field options unknown = %v, want %v", got, fieldOption)
		}
		if got := step.ProtoReflect().GetUnknown(); len(got) != 0 {
			t.Errorf("file-level unknown = %v, want none", got)
		}
	})

	t.Run("a source below a file of the module is refused naming both origins", func(t *testing.T) {
		tests := []struct {
			name      string
			generated map[string]string
			sources   map[string]string
			where     string
			what      string
		}{
			{
				"a generated file with a source below it",
				map[string]string{"x": "a file"}, map[string]string{"x/y": "below it"},
				"x/y", "written by release/go, lies below the file x written by generated",
			},
			{
				"a source file with a generated one below it",
				map[string]string{"x/y": "below it"}, map[string]string{"x": "a file"},
				"x/y", "written by generated, lies below the file x written by release/go",
			},
			{
				"deeper nesting",
				map[string]string{"a": "a file"}, map[string]string{"a/b/c": "below it"},
				"a/b/c", "written by release/go, lies below the file a written by generated",
			},
			{
				"below go.mod",
				nil, map[string]string{"go.mod/x": "below it"},
				"go.mod/x", "written by release/go, lies below the file go.mod written by go.mod of the release",
			},
			{
				"below the catalogue",
				nil, map[string]string{"ergaleia/schemacatalogue/v1/catalogue.txtpb/x": "below it"},
				"ergaleia/schemacatalogue/v1/catalogue.txtpb/x", "lies below the file ergaleia/schemacatalogue/v1/catalogue.txtpb written by catalogue.txtpb",
			},
			{
				"below a revision",
				nil, map[string]string{"ergaleia/third_party/antigravity/revisions/v1_6_4.binpb/x": "below it"},
				"ergaleia/third_party/antigravity/revisions/v1_6_4.binpb/x", "lies below the file ergaleia/third_party/antigravity/revisions/v1_6_4.binpb written by revision v1_6_4 of head.binpb",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newModuleFixture(t)
				fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(tt.generated)}
				fx.inputs.Sources = check.Dir{Name: "release/go", FS: tree(tt.sources)}

				files, problems := check.AssembleGoModule(fx.inputs)

				requireOneProblem(t, problems, tt.where, tt.what)
				if files != nil {
					t.Errorf("returned %d files alongside a problem", len(files))
				}
			})
		}
	})

	t.Run("a file and a sibling directory of a similar name do not conflict", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{"x": "a file", "x.go": "a sibling"})}
		fx.inputs.Sources = check.Dir{Name: "release/go", FS: tree(map[string]string{"xy/z": "another directory"})}

		_, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
	})

	t.Run("the same inputs give the same bytes", func(t *testing.T) {
		fx := newModuleFixture(t)

		first, problems := check.AssembleGoModule(fx.inputs)
		requireNoProblems(t, problems)
		for range 5 {
			again, problems := check.AssembleGoModule(newModuleFixture(t).inputs)

			requireNoProblems(t, problems)
			if !slices.Equal(namesOf(first), namesOf(again)) {
				t.Fatalf("names differ: %v vs %v", namesOf(first), namesOf(again))
			}
			for i := range first {
				if !bytes.Equal(first[i].Data, again[i].Data) {
					t.Errorf("%s differs between runs", first[i].Name)
				}
			}
		}
	})

	t.Run("go.mod takes the go directive and protobuf version from the tool's go.mod and nothing else", func(t *testing.T) {
		tests := []struct{ version, module string }{
			{"v0.4.0", moduleBase},
			{"v1.2.3", moduleBase},
			{"v2.0.0", moduleBase + "/v2"},
			{"v10.1.0", moduleBase + "/v10"},
		}
		for _, tt := range tests {
			fx := newModuleFixture(t)
			fx.inputs.Version = tt.version

			files, problems := check.AssembleGoModule(fx.inputs)

			requireNoProblems(t, problems)
			mod, err := modfile.Parse("go.mod", filesByPath(files)["go.mod"], nil)
			if err != nil {
				t.Fatalf("%s: go.mod does not parse: %v\n%s", tt.version, err, filesByPath(files)["go.mod"])
			}
			if mod.Module.Mod.Path != tt.module {
				t.Errorf("%s: module = %q, want %q", tt.version, mod.Module.Mod.Path, tt.module)
			}
			if mod.Go == nil || mod.Go.Version != "1.27.5" {
				t.Errorf("%s: go directive = %v, want 1.27.5", tt.version, mod.Go)
			}
			if len(mod.Require) != 1 || mod.Require[0].Mod.Path != protobufPath || mod.Require[0].Mod.Version != "v1.36.12" || mod.Require[0].Indirect {
				t.Errorf("%s: require = %+v, want only a direct %s v1.36.12", tt.version, mod.Require, protobufPath)
			}
			if mod.Toolchain != nil || len(mod.Replace) != 0 || len(mod.Exclude) != 0 {
				t.Errorf("%s: go.mod carries toolchain %v, replace %v or exclude %v of the tool", tt.version, mod.Toolchain, mod.Replace, mod.Exclude)
			}
		}
	})

	t.Run("a directory named like the antigravity one but longer is not an Antigravity revision", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{
			"ergaleia/third_party/antigravity_extra/x.pb.go": "package extra\n",
			"ergaleia/third_party/antigravityx.go":           "package x\n",
		})}
		fx.plain["extra"] = protoFile("ergaleia/third_party/antigravity_extra/a.proto", "extra", message{"A", []string{"id"}})
		set := decodeSet(t, fx.inputs.Image.Data)
		set.File = append(set.File, fx.plain["extra"])
		data, err := proto.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		fx.inputs.Image.Data = data

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		got := namesOf(files)
		for _, want := range []string{"ergaleia/third_party/antigravity_extra/x.pb.go", "ergaleia/third_party/antigravityx.go"} {
			if !slices.Contains(got, want) {
				t.Errorf("files lack %s: %v", want, got)
			}
		}
		for _, name := range got {
			if strings.Contains(name, "revisions/") && !strings.HasSuffix(name, "/v1_6_4.binpb") && !strings.HasSuffix(name, "/v2_0_0.binpb") {
				t.Errorf("unexpected revision file %s", name)
			}
		}
	})

	t.Run("an empty generated directory is accepted", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Generated = check.Dir{Name: "generated", FS: fstest.MapFS{}}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		if !slices.Contains(namesOf(files), "go.mod") {
			t.Errorf("files = %v", namesOf(files))
		}
	})

	t.Run("generated Go under the Antigravity directory is refused naming the file and the exclusion", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{
			"ergaleia/x/v1/x.pb.go":                           "package xv1\n",
			"ergaleia/third_party/antigravity/v1_6_4/step.go": "package step\n",
		})}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireOneProblem(t, problems, "generated/ergaleia/third_party/antigravity/v1_6_4/step.go", "the generation template must exclude "+excludedPath)
		if files != nil {
			t.Errorf("returned %d files alongside a problem", len(files))
		}
	})

	t.Run("a path written by both the sources and the generated tree is refused", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{
			"ergaleia/schemacatalogue/v1/load.go": "package generated\n",
		})}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireOneProblem(t, problems, "ergaleia/schemacatalogue/v1/load.go", "written by both generated and release/go")
		if files != nil {
			t.Errorf("returned %d files alongside a problem", len(files))
		}
	})

	t.Run("a source that would overwrite a path the module writes itself is refused", func(t *testing.T) {
		tests := []struct {
			name   string
			where  string
			source string
			from   string
			into   func(*moduleFixture, string)
		}{
			{
				"go.mod among the sources", "go.mod", "go.mod", "go.mod of the release and release/go",
				func(fx *moduleFixture, p string) {
					fx.inputs.Sources = check.Dir{Name: "release/go", FS: tree(map[string]string{p: "module x\n"})}
				},
			},
			{
				"catalogue.txtpb among the sources", "ergaleia/schemacatalogue/v1/catalogue.txtpb", "ergaleia/schemacatalogue/v1/catalogue.txtpb", "release/go and catalogue.txtpb",
				func(fx *moduleFixture, p string) {
					fx.inputs.Sources = check.Dir{Name: "release/go", FS: tree(map[string]string{p: "entries {}\n"})}
				},
			},
			{
				"a revision among the sources", "ergaleia/third_party/antigravity/revisions/v1_6_4.binpb", "ergaleia/third_party/antigravity/revisions/v1_6_4.binpb", "release/go and revision v1_6_4 of head.binpb",
				func(fx *moduleFixture, p string) {
					fx.inputs.Sources = check.Dir{Name: "release/go", FS: tree(map[string]string{p: "x"})}
				},
			},
			{
				"go.mod among the generated files", "go.mod", "go.mod", "go.mod of the release and generated",
				func(fx *moduleFixture, p string) {
					fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{p: "module x\n"})}
				},
			},
			{
				"catalogue.txtpb among the generated files", "ergaleia/schemacatalogue/v1/catalogue.txtpb", "ergaleia/schemacatalogue/v1/catalogue.txtpb", "generated and catalogue.txtpb",
				func(fx *moduleFixture, p string) {
					fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{p: "x"})}
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newModuleFixture(t)
				tt.into(&fx, tt.source)

				files, problems := check.AssembleGoModule(fx.inputs)

				requireOneProblem(t, problems, tt.where, "written by both "+tt.from)
				if files != nil {
					t.Errorf("returned %d files alongside a problem", len(files))
				}
			})
		}
	})

	t.Run("an entry that is not a regular file is refused", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Sources = check.Dir{Name: "release/go", FS: fstest.MapFS{
			"ergaleia/link.go": {Data: []byte("../elsewhere"), Mode: fs.ModeSymlink | 0o777},
		}}

		_, problems := check.AssembleGoModule(fx.inputs)

		requireOneProblem(t, problems, "release/go/ergaleia/link.go", "is not a regular file")
	})

	t.Run("an unreadable file is a problem naming the directory", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Sources = check.Dir{Name: "release/go", FS: unreadableFS{MapFS: fstest.MapFS{"ergaleia/a.go": {Data: []byte("a")}}, name: "ergaleia/a.go"}}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireOneProblem(t, problems, "release/go", "cannot read: boom")
		if files != nil {
			t.Errorf("returned %d files alongside a problem", len(files))
		}
	})

	t.Run("an image without Antigravity files holds no revision", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Image = imageFile(t, "head.binpb", catalogueFile(), timestampFile())

		files, problems := check.AssembleGoModule(fx.inputs)

		requireOneProblem(t, problems, "head.binpb", "holds no revision under "+antigravityDir)
		if files != nil {
			t.Errorf("returned %d files alongside a problem", len(files))
		}
	})

	t.Run("a file directly inside the Antigravity directory", func(t *testing.T) {
		stray := protoFile(antigravityDir+"/stray.proto", "stray", message{"Stray", []string{"id"}})
		step, types := revisionFiles(revisionOne, "antigravity.v1_6_4")

		t.Run("next to a valid revision", func(t *testing.T) {
			fx := newModuleFixture(t)
			fx.inputs.Image = imageFile(t, "head.binpb", catalogueFile(), timestampFile(), types, step, stray)

			files, problems := check.AssembleGoModule(fx.inputs)

			requireOneProblem(t, problems, "head.binpb", "file "+antigravityDir+"/stray.proto is not inside a revision directory of "+antigravityDir)
			if files != nil {
				t.Errorf("returned %d files alongside a problem", len(files))
			}
		})

		t.Run("alone it is not also reported as holding no revision", func(t *testing.T) {
			fx := newModuleFixture(t)
			fx.inputs.Image = imageFile(t, "head.binpb", catalogueFile(), stray)

			_, problems := check.AssembleGoModule(fx.inputs)

			requireOneProblem(t, problems, "head.binpb", "not inside a revision directory")
		})
	})

	t.Run("a revision directory that is not a single path segment", func(t *testing.T) {
		fx := newModuleFixture(t)
		odd := protoFile(antigravityDir+`/a\b/x.proto`, "odd", message{"X", []string{"id"}})
		fx.inputs.Image = imageFile(t, "head.binpb", catalogueFile(), odd)

		_, problems := check.AssembleGoModule(fx.inputs)

		requireOneProblem(t, problems, "head.binpb", "is not inside a revision directory")
	})

	t.Run("an image that cannot be used", func(t *testing.T) {
		withoutEntries := catalogueFileWith(func(catalogue, _ *descriptorpb.DescriptorProto) { catalogue.Field = nil })
		missingDependency := protoFile("ergaleia/third_party/antigravity/v1_6_4/a.proto", "a", message{"A", []string{"id"}})
		missingDependency.Dependency = []string{"nowhere.proto"}
		tests := []struct {
			name  string
			image []byte
			want  string
		}{
			{"bytes that are no descriptor set", []byte("\xff\xff\xff"), "decoding a binary FileDescriptorSet"},
			{"an empty image", nil, "holds no files"},
			{"a file importing what the image lacks", marshalSet(t, catalogueFile(), missingDependency), "building descriptors"},
			{"no catalogue message", marshalSet(t, vendorFile()), "message ergaleia.schemacatalogue.v1.Catalogue is not in the image"},
			{"a catalogue message without entries", marshalSet(t, withoutEntries, vendorFile()), "has no repeated message field entries"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newModuleFixture(t)
				fx.inputs.Image = check.File{Name: "head.binpb", Data: tt.image}

				files, problems := check.AssembleGoModule(fx.inputs)

				requireOneProblem(t, problems, "head.binpb", tt.want)
				if files != nil {
					t.Errorf("returned %d files alongside a problem", len(files))
				}
			})
		}
	})

	t.Run("a catalogue that does not parse as the image's catalogue message", func(t *testing.T) {
		tests := map[string]string{
			"an unknown field": gmCatalogueText() + "bogus: \"x\"\n",
			"unbalanced text":  "entries {\n  vendor: \"antigravity\"\n",
			"a wrong type":     "entries {\n  vendor: 1\n}\n",
		}
		for name, text := range tests {
			t.Run(name, func(t *testing.T) {
				fx := newModuleFixture(t)
				fx.inputs.Catalogue = check.File{Name: "catalogue.txtpb", Data: []byte(text)}

				files, problems := check.AssembleGoModule(fx.inputs)

				requireOneProblem(t, problems, "catalogue.txtpb", "does not parse as ergaleia.schemacatalogue.v1.Catalogue")
				if files != nil {
					t.Errorf("returned %d files alongside a problem", len(files))
				}
			})
		}
	})

	t.Run("a tool go.mod that cannot yield the release's", func(t *testing.T) {
		tests := []struct {
			name string
			mod  string
			want string
		}{
			{"no go directive", "module m\n\nrequire google.golang.org/protobuf v1.36.12\n", "has no go directive"},
			{"empty", "", "has no go directive"},
			{"no protobuf requirement", "module m\n\ngo 1.27.5\n\nrequire golang.org/x/mod v0.44.0\n", "does not require " + protobufPath},
			{"a protobuf lookalike", "module m\n\ngo 1.27.5\n\nrequire google.golang.org/protobuf/x v1.36.12\n", "does not require " + protobufPath},
			{"not a go.mod", "go 1.27.5\nrequire (\n", "does not parse as go.mod"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newModuleFixture(t)
				fx.inputs.ToolGoMod = check.File{Name: toolModName, Data: []byte(tt.mod)}

				files, problems := check.AssembleGoModule(fx.inputs)

				requireOneProblem(t, problems, toolModName, tt.want)
				if files != nil {
					t.Errorf("returned %d files alongside a problem", len(files))
				}
			})
		}
	})

	t.Run("independent problems are all reported", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.ToolGoMod = check.File{Name: toolModName, Data: []byte("module m\n")}
		fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{revisionOne + "/step.go": "package s\n"})}
		fx.inputs.Catalogue = check.File{Name: "catalogue.txtpb", Data: []byte("bogus: 1\n")}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireProblemsInAnyOrder(t, problems,
			toolModName+": has no go directive",
			"generated/"+revisionOne+"/step.go: generated Go for an Antigravity revision",
			"catalogue.txtpb: does not parse as",
		)
		if files != nil {
			t.Errorf("returned %d files alongside problems", len(files))
		}
	})

	t.Run("an invalid version is the only problem", func(t *testing.T) {
		for _, version := range []string{"", "1.0.0", "v1", "v1.0.0-rc1", "v01.0.0", "latest"} {
			fx := newModuleFixture(t)
			fx.inputs.Version = version
			fx.inputs.ToolGoMod = check.File{Name: toolModName, Data: []byte("not a go.mod [")}
			fx.inputs.Catalogue = check.File{Name: "catalogue.txtpb", Data: []byte("bogus: 1\n")}
			fx.inputs.Image = check.File{Name: "head.binpb", Data: nil}

			files, problems := check.AssembleGoModule(fx.inputs)

			requireOneProblem(t, problems, "version", "is not of the form vMAJOR.MINOR.PATCH")
			if files != nil {
				t.Errorf("version %q: returned %d files alongside a problem", version, len(files))
			}
		}
	})
}

type unreadableFS struct {
	fstest.MapFS
	name string
}

func (u unreadableFS) ReadFile(name string) ([]byte, error) {
	if name == u.name {
		return nil, errors.New("boom")
	}
	return u.MapFS.ReadFile(name)
}

func (u unreadableFS) Open(name string) (fs.File, error) {
	if name == u.name {
		return nil, errors.New("boom")
	}
	return u.MapFS.Open(name)
}
