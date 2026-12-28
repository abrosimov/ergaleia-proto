package check_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

const (
	moduleBase     = "github.com/abrosimov/ergaleia-proto"
	protobufPath   = "google.golang.org/protobuf"
	antigravityDir = "ergaleia/third_party/antigravity"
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

type templateOverride struct {
	FileOption string `yaml:"file_option"`
	Path       string `yaml:"path"`
	Value      string `yaml:"value"`
}

type templateInput struct {
	Directory    string   `yaml:"directory"`
	ExcludePaths []string `yaml:"exclude_paths"`
}

type templatePlugin struct {
	Remote string    `yaml:"remote"`
	Out    string    `yaml:"out"`
	Opt    yaml.Node `yaml:"opt"`
}

type generationTemplate struct {
	Version string `yaml:"version"`
	Managed struct {
		Enabled  bool               `yaml:"enabled"`
		Override []templateOverride `yaml:"override"`
	} `yaml:"managed"`
	Plugins []templatePlugin `yaml:"plugins"`
	Inputs  []templateInput  `yaml:"inputs"`
}

type optForm struct {
	list   bool
	values []string
}

func (p templatePlugin) opt(t *testing.T) (optForm, bool) {
	t.Helper()
	switch p.Opt.Kind {
	case 0:
		return optForm{}, false
	case yaml.ScalarNode:
		return optForm{values: []string{p.Opt.Value}}, true
	case yaml.SequenceNode:
		form := optForm{list: true}
		for _, item := range p.Opt.Content {
			form.values = append(form.values, item.Value)
		}
		return form, true
	default:
		t.Fatalf("opt of plugin %q has kind %v", p.Remote, p.Opt.Kind)
		return optForm{}, false
	}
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

func repositoryGoTemplate(t *testing.T, version, out string) []byte {
	t.Helper()
	got, problems := check.GoTemplate(check.File{Name: templateName, Data: repositoryTemplate(t)}, version, out)
	requireNoProblems(t, problems)
	return got
}

func templateWithPlugins(plugins string) string {
	return "version: v2\nmanaged:\n  override:\n    - file_option: go_package_prefix\n      value: example.com/old\nplugins:\n" + plugins
}

func templateWithOverrides(overrides string) string {
	return "version: v2\nmanaged:\n  override:\n    - file_option: go_package_prefix\n      value: example.com/old\n" +
		overrides + "plugins:\n  - remote: r\n    out: .\n"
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
	t.Run("the repository template at v0.4.0 changes only out and keeps its overrides and inputs", func(t *testing.T) {
		before := decodeTemplate(t, repositoryTemplate(t))

		after := decodeTemplate(t, repositoryGoTemplate(t, "v0.4.0", "X"))

		if len(before.Managed.Override) < 2 || before.Managed.Override[0].FileOption != "go_package_prefix" || before.Managed.Override[0].Value != moduleBase {
			t.Fatalf("precondition: the template's overrides = %+v, want go_package_prefix %q and go_package overrides", before.Managed.Override, moduleBase)
		}
		if !slices.Equal(after.Managed.Override, before.Managed.Override) {
			t.Errorf("managed.override = %+v, want the template's %+v", after.Managed.Override, before.Managed.Override)
		}
		if len(after.Plugins) != len(before.Plugins) || len(after.Plugins) == 0 {
			t.Fatalf("plugins = %+v, want the %d of the template", after.Plugins, len(before.Plugins))
		}
		for i, p := range after.Plugins {
			beforeOpt, _ := before.Plugins[i].opt(t)
			afterOpt, _ := p.opt(t)
			if p.Out != "X" || p.Remote != before.Plugins[i].Remote || !reflect.DeepEqual(afterOpt, beforeOpt) {
				t.Errorf("plugin %d = %+v, want only out changed from %+v", i+1, p, before.Plugins[i])
			}
		}
		if !reflect.DeepEqual(after.Inputs, before.Inputs) || len(after.Inputs) != 1 || after.Inputs[0].Directory != "proto" {
			t.Errorf("inputs = %+v, want the template's %+v", after.Inputs, before.Inputs)
		}
		if after.Version != "v2" || !after.Managed.Enabled {
			t.Errorf("version = %q, managed.enabled = %v", after.Version, after.Managed.Enabled)
		}
	})

	t.Run("the repository template keeps its comments", func(t *testing.T) {
		got := repositoryGoTemplate(t, "v0.4.0", "X")

		for _, comment := range []string{"# No .proto file declares go_package", "# The Antigravity revision's vendor paths cannot be Go packages"} {
			if !strings.Contains(string(got), comment) {
				t.Errorf("output lacks the comment %q:\n%s", comment, got)
			}
		}
	})

	t.Run("a major of 2 or more suffixes the prefix, every go_package override and module=", func(t *testing.T) {
		before := decodeTemplate(t, repositoryTemplate(t))
		tests := map[string]string{
			"v0.4.0":  moduleBase,
			"v1.0.0":  moduleBase,
			"v2.0.0":  moduleBase + "/v2",
			"v3.1.0":  moduleBase + "/v3",
			"v12.0.1": moduleBase + "/v12",
		}
		for version, want := range tests {
			t.Run(version, func(t *testing.T) {
				after := decodeTemplate(t, repositoryGoTemplate(t, version, "X"))

				var goPackages int
				for i, o := range after.Managed.Override {
					released := before.Managed.Override[i]
					switch o.FileOption {
					case "go_package_prefix":
						if o.Value != want {
							t.Errorf("go_package_prefix = %q, want %q", o.Value, want)
						}
					case "go_package":
						goPackages++
						if wantValue := want + strings.TrimPrefix(released.Value, moduleBase); o.Value != wantValue || o.Path != released.Path {
							t.Errorf("go_package override of %s = %q, want %q at path %s", o.Path, o.Value, wantValue, released.Path)
						}
					}
				}
				if goPackages == 0 {
					t.Fatal("the template has no go_package override to rewrite")
				}
				for i, p := range after.Plugins {
					if got, _ := p.opt(t); !got.list || !slices.Equal(got.values, []string{"module=" + want}) {
						t.Errorf("plugin %d opt = %+v, want the list [module=%s]", i+1, got, want)
					}
				}
			})
		}
	})

	t.Run("feeding the output back changes nothing", func(t *testing.T) {
		for _, version := range []string{"v0.4.0", "v2.0.0", "v2.3.0", "v10.2.3"} {
			first := repositoryGoTemplate(t, version, "X")

			second, problems := check.GoTemplate(check.File{Name: templateName, Data: first}, version, "X")

			requireNoProblems(t, problems)
			if !bytes.Equal(first, second) {
				t.Errorf("%s: second pass differs:\nfirst:\n%s\nsecond:\n%s", version, first, second)
			}
		}
	})

	t.Run("the output of one major is read as input for another", func(t *testing.T) {
		for _, tt := range []struct{ from, to string }{
			{"v2.0.0", "v3.0.0"},
			{"v3.0.0", "v2.0.0"},
			{"v2.0.0", "v0.4.0"},
			{"v0.4.0", "v12.0.0"},
		} {
			intermediate := repositoryGoTemplate(t, tt.from, "X")

			got, problems := check.GoTemplate(check.File{Name: templateName, Data: intermediate}, tt.to, "X")

			requireNoProblems(t, problems)
			if want := repositoryGoTemplate(t, tt.to, "X"); !bytes.Equal(got, want) {
				t.Errorf("%s then %s differs from %s alone:\n%s\nwant:\n%s", tt.from, tt.to, tt.to, got, want)
			}
		}
	})

	t.Run("every plugin gets out, go_package_prefix and go_package overrides move, and module= follows", func(t *testing.T) {
		got, problems := goTemplateOf(`version: v2
managed:
  enabled: true
  override:
    - file_option: java_package_prefix
      value: com.example
    - file_option: go_package_prefix
      value: example.com/old
    - file_option: go_package
      path: a/b.proto
      value: github.com/abrosimov/ergaleia-proto/a/b
    - file_option: go_package_prefix
      value: example.com/older
plugins:
  - remote: buf.build/protocolbuffers/go
    out: first
    opt:
      - module=github.com/abrosimov/ergaleia-proto
  - local: protoc-gen-other
    out: second
inputs:
  - directory: proto
`, "v2.0.0", "gen")

		requireNoProblems(t, problems)
		tmpl := decodeTemplate(t, got)
		wantValues := []string{"com.example", moduleBase + "/v2", moduleBase + "/v2/a/b", moduleBase + "/v2"}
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
		if opt, _ := tmpl.Plugins[0].opt(t); !slices.Equal(opt.values, []string{"module=" + moduleBase + "/v2"}) {
			t.Errorf("plugin 1 opt = %+v, want module= at /v2", opt)
		}
		if _, has := tmpl.Plugins[1].opt(t); has {
			t.Errorf("plugin 2 gained an opt: %+v", tmpl.Plugins[1].Opt)
		}
	})

	t.Run("a go_package override is rewritten whatever form its path takes", func(t *testing.T) {
		tests := []struct{ name, value, version, want string }{
			{"the module root itself", moduleBase, "v2.0.0", moduleBase + "/v2"},
			{"a package below the root", moduleBase + "/x/y", "v3.0.0", moduleBase + "/v3/x/y"},
			{"a package already below another major", moduleBase + "/v2/x/y", "v3.0.0", moduleBase + "/v3/x/y"},
			{"the root with a major suffix", moduleBase + "/v2", "v0.4.0", moduleBase},
			{"a v1 directory is a package directory, not a major", moduleBase + "/v1/x", "v2.0.0", moduleBase + "/v2/v1/x"},
			{"a v-prefixed directory that is not a major", moduleBase + "/v2x/y", "v2.0.0", moduleBase + "/v2/v2x/y"},
			{"a directory v0", moduleBase + "/v0/y", "v2.0.0", moduleBase + "/v2/v0/y"},
			{"directory names that only contain dots", moduleBase + "/a..b/..x/y.z", "v2.0.0", moduleBase + "/v2/a..b/..x/y.z"},
			{"a dot-prefixed directory", moduleBase + "/.hidden/y", "v0.4.0", moduleBase + "/.hidden/y"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, problems := goTemplateOf(templateWithOverrides("    - file_option: go_package\n      path: a.proto\n      value: "+tt.value+"\n"), tt.version, "X")

				requireNoProblems(t, problems)
				if o := decodeTemplate(t, got).Managed.Override[1]; o.Value != tt.want {
					t.Errorf("value = %q, want %q", o.Value, tt.want)
				}
			})
		}
	})

	t.Run("a go_package override outside the module is refused and no template is returned", func(t *testing.T) {
		tests := []struct{ name, value string }{
			{"another host", "example.com/x"},
			{"a module whose name continues the module's", moduleBase + "-other/x"},
			{"a name that only starts with the module's", moduleBase + "x"},
			{"the module with a trailing slash", moduleBase + "/"},
			{"a prefix of the module", "github.com/abrosimov"},
			{"an empty value", ""},
			{"a dot-dot segment leaving the module", moduleBase + "/../x"},
			{"a dot segment", moduleBase + "/ergaleia/./x"},
			{"a dot-dot segment below a major suffix", moduleBase + "/v2/../x"},
			{"a trailing dot-dot segment", moduleBase + "/x/.."},
			{"a lone dot", moduleBase + "/."},
			{"an empty segment between packages", moduleBase + "/a//b"},
			{"a trailing slash after a package", moduleBase + "/x/"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, problems := goTemplateOf(templateWithOverrides("    - file_option: go_package\n      path: a.proto\n      value: \""+tt.value+"\"\n"), "v2.0.0", "X")

				requireOneProblem(t, problems, templateName, `managed.override go_package "`+tt.value+`" is not a package of `+moduleBase)
				if got != nil {
					t.Errorf("returned %q alongside a problem", got)
				}
			})
		}
	})

	t.Run("one go_package override outside the module refuses the template although others are fine", func(t *testing.T) {
		got, problems := goTemplateOf(templateWithOverrides(
			"    - file_option: go_package\n      path: a.proto\n      value: "+moduleBase+"/a\n"+
				"    - file_option: go_package\n      path: b.proto\n      value: example.com/b\n",
		), "v2.0.0", "X")

		requireOneProblem(t, problems, templateName, `"example.com/b" is not a package of `+moduleBase)
		if got != nil {
			t.Errorf("returned %q alongside a problem", got)
		}
	})

	t.Run("module= is rewritten and the rest of opt is kept", func(t *testing.T) {
		const newModule = moduleBase + "/v2"
		tests := []struct {
			name string
			opt  string
			want optForm
		}{
			{"a string that is only module=", " module=" + moduleBase, optForm{values: []string{"module=" + newModule}}},
			{"a comma-joined string", " a=b,module=old", optForm{values: []string{"a=b,module=" + newModule}}},
			{"module= between other options", " a=b,module=old,c=d", optForm{values: []string{"a=b,module=" + newModule + ",c=d"}}},
			{"a quoted string", ` "module=old"`, optForm{values: []string{"module=" + newModule}}},
			{"a list", "\n      - Mfoo=bar\n      - module=old\n      - paths=import", optForm{list: true, values: []string{"Mfoo=bar", "module=" + newModule, "paths=import"}}},
			{"a list item that is comma-joined", "\n      - a=b,module=old", optForm{list: true, values: []string{"a=b,module=" + newModule}}},
			{"a string without module=", " paths=import", optForm{values: []string{"paths=import"}}},
			{"look-alikes of module=", " xmodule=old,a=module=old,module", optForm{values: []string{"xmodule=old,a=module=old,module"}}},
			{"an empty list", " []", optForm{list: true}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, problems := goTemplateOf(templateWithPlugins("  - remote: r\n    out: old\n    opt:"+tt.opt+"\n"), "v2.0.0", "X")

				requireNoProblems(t, problems)
				plugin := decodeTemplate(t, got).Plugins[0]
				opt, has := plugin.opt(t)
				if !has || opt.list != tt.want.list || !slices.Equal(opt.values, tt.want.values) {
					t.Errorf("opt = %+v (present %v), want %+v", opt, has, tt.want)
				}
				if plugin.Out != "X" || plugin.Remote != "r" {
					t.Errorf("plugin = %+v, want out X and remote r", plugin)
				}
			})
		}
	})

	t.Run("a plugin without opt is accepted and gains none", func(t *testing.T) {
		got, problems := goTemplateOf(templateWithPlugins("  - remote: r\n    out: old\n  - remote: s\n    out: older\n    opt: module=old\n"), "v2.0.0", "X")

		requireNoProblems(t, problems)
		plugins := decodeTemplate(t, got).Plugins
		if _, has := plugins[0].opt(t); has {
			t.Errorf("plugin 1 gained an opt: %+v", plugins[0].Opt)
		}
		if opt, _ := plugins[1].opt(t); !slices.Equal(opt.values, []string{"module=" + moduleBase + "/v2"}) {
			t.Errorf("plugin 2 opt = %+v, want module= at /v2", opt)
		}
	})

	t.Run("inputs are neither read nor written", func(t *testing.T) {
		const head = "version: v2\nmanaged:\n  override:\n    - file_option: go_package_prefix\n      value: example.com/old\nplugins:\n  - remote: r\n    out: .\n"
		tests := []struct {
			name     string
			inputs   string
			contains string
			absent   string
		}{
			{"none", "", "", "inputs"},
			{"a scalar", "inputs: proto\n", "inputs: proto\n", ""},
			{"an empty list", "inputs: []\n", "inputs: []\n", ""},
			{"a list of scalars", "inputs:\n  - proto\n", "inputs:\n  - proto\n", ""},
			{"without the Antigravity exclusion", "inputs:\n  - directory: proto\n", "directory: proto\n", "exclude_paths"},
			{"with their own exclusions", "inputs:\n  - directory: a\n    exclude_paths:\n      - a/keep\n", "exclude_paths:\n      - a/keep\n", ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, problems := goTemplateOf(head+tt.inputs, "v0.4.0", "X")

				requireNoProblems(t, problems)
				if tt.contains != "" && !strings.Contains(string(got), tt.contains) {
					t.Errorf("output lacks %q:\n%s", tt.contains, got)
				}
				if tt.absent != "" && strings.Contains(string(got), tt.absent) {
					t.Errorf("output holds %q:\n%s", tt.absent, got)
				}
			})
		}
	})

	t.Run("an out that is not a plain YAML scalar survives as the same string", func(t *testing.T) {
		for _, out := range []string{"a: b #c", "- x", "", "'quoted'", "multi\nline", "true", "123"} {
			got := repositoryGoTemplate(t, "v0.4.0", out)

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
			{
				"a go_package without a value",
				templateWithOverrides("    - file_option: go_package\n      path: a.proto\n"),
				"managed.override go_package has no scalar value",
			},
			{
				"a go_package whose value is a list",
				templateWithOverrides("    - file_option: go_package\n      path: a.proto\n      value: [a]\n"),
				"managed.override go_package has no scalar value",
			},
			{
				"an opt that is a mapping",
				templateWithPlugins("  - remote: r\n    out: .\n    opt:\n      module: old\n"),
				"plugin 1: opt is neither a string nor a list of strings",
			},
			{
				"an opt list holding a mapping",
				templateWithPlugins("  - remote: r\n    out: .\n    opt:\n      - module=old\n      - module: old\n"),
				"plugin 1: opt is neither a string nor a list of strings",
			},
			{
				"an opt list holding a list",
				templateWithPlugins("  - remote: r\n    out: .\n    opt:\n      - [module=old]\n"),
				"plugin 1: opt is neither a string nor a list of strings",
			},
			{
				"the opt of the second plugin is a mapping",
				templateWithPlugins("  - remote: r\n    out: .\n    opt: module=old\n  - remote: s\n    out: .\n    opt:\n      module: old\n"),
				"plugin 2: opt is neither a string nor a list of strings",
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

const (
	generatedRevisionOne = antigravityDir + "/v1_6_4/gemini_coder/proto/trajectory.pb.go"
	generatedRevisionTwo = antigravityDir + "/v2_0_0/step.pb.go"
)

type moduleFixture struct {
	inputs check.GoModuleInputs
}

// newModuleFixture holds generated Go under two Antigravity revisions beside the other packages,
// as buf generates it when no vendor tree is excluded.
func newModuleFixture(t *testing.T) moduleFixture {
	t.Helper()
	return moduleFixture{
		inputs: check.GoModuleInputs{
			Version: "v0.4.0",
			Generated: check.Dir{Name: "generated", FS: tree(map[string]string{
				"ergaleia/x/v1/x.pb.go":                       "package xv1\n",
				"ergaleia/schemacatalogue/v1/catalogue.pb.go": "package schemacataloguev1\n",
				generatedRevisionOne:                          "package proto\n",
				generatedRevisionTwo:                          "package v2_0_0\n",
			})},
			Sources: check.Dir{Name: "release/go", FS: tree(map[string]string{
				"ergaleia/schemacatalogue/v1/load.go": "package schemacataloguev1\n\n// Load\n",
			})},
			Image:     imageFile(t, "head.binpb", catalogueFile(), vendorFile()),
			Catalogue: check.File{Name: "catalogue.txtpb", Data: []byte(gmCatalogueText())},
			ToolGoMod: check.File{Name: toolModName, Data: []byte(toolGoMod)},
		},
	}
}

func TestAssembleGoModule(t *testing.T) {
	t.Run("every input is written at its path, sorted, with generated Go under the Antigravity directory", func(t *testing.T) {
		fx := newModuleFixture(t)

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		want := []string{
			"ergaleia/schemacatalogue/v1/catalogue.pb.go",
			"ergaleia/schemacatalogue/v1/catalogue.txtpb",
			"ergaleia/schemacatalogue/v1/load.go",
			generatedRevisionOne,
			generatedRevisionTwo,
			"ergaleia/x/v1/x.pb.go",
			"go.mod",
		}
		if got := namesOf(files); !slices.Equal(got, want) {
			t.Fatalf("files = %v, want %v", got, want)
		}
		byPath := filesByPath(files)
		for path, want := range map[string]string{
			"ergaleia/x/v1/x.pb.go":                       "package xv1\n",
			"ergaleia/schemacatalogue/v1/catalogue.pb.go": "package schemacataloguev1\n",
			"ergaleia/schemacatalogue/v1/load.go":         "package schemacataloguev1\n\n// Load\n",
			generatedRevisionOne:                          "package proto\n",
			generatedRevisionTwo:                          "package v2_0_0\n",
		} {
			if string(byPath[path]) != want {
				t.Errorf("%s = %q, want %q", path, byPath[path], want)
			}
		}
	})

	t.Run("no revision descriptor set is written", func(t *testing.T) {
		fx := newModuleFixture(t)

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		for _, name := range namesOf(files) {
			if strings.HasSuffix(name, ".binpb") || strings.Contains(name, "/revisions/") {
				t.Errorf("the module holds the descriptor-set file %s", name)
			}
		}
	})

	t.Run("the image's Antigravity files do not add files to the module", func(t *testing.T) {
		fx := newModuleFixture(t)
		richer := newModuleFixture(t)
		richer.inputs.Image = imageFile(t, "head.binpb", catalogueFile(), vendorFile(),
			protoFile(antigravityDir+"/v2_0_0/step.proto", "antigravity.v2_0_0", message{"Step", []string{"id"}}))

		plain, problems := check.AssembleGoModule(fx.inputs)
		requireNoProblems(t, problems)
		got, problems := check.AssembleGoModule(richer.inputs)

		requireNoProblems(t, problems)
		if !slices.Equal(namesOf(plain), namesOf(got)) {
			t.Errorf("files = %v, want %v", namesOf(got), namesOf(plain))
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

	t.Run("a catalogue with later_versions entries is accepted and written as given", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Catalogue.Data = []byte(gmCatalogueText() + catalogueText(laterEntry()))

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		if got := filesByPath(files)["ergaleia/schemacatalogue/v1/catalogue.txtpb"]; !bytes.Equal(got, fx.inputs.Catalogue.Data) {
			t.Errorf("catalogue.txtpb = %q, want %q", got, fx.inputs.Catalogue.Data)
		}
	})

	t.Run("a catalogue with later_versions is refused by an image whose Entry lacks the field", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Image = imageFile(t, "head.binpb", catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) { e.Field = e.Field[:6] }), vendorFile())
		fx.inputs.Catalogue.Data = []byte(gmCatalogueText() + catalogueText(laterEntry()))

		files, problems := check.AssembleGoModule(fx.inputs)

		requireOneProblem(t, problems, "catalogue.txtpb", "does not parse as ergaleia.schemacatalogue.v1.Catalogue")
		if files != nil {
			t.Errorf("returned %d files alongside a problem", len(files))
		}
	})

	t.Run("a catalogue without later_versions is accepted by an image whose Entry lacks the field", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Image = imageFile(t, "head.binpb", catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) { e.Field = e.Field[:6] }), vendorFile())

		_, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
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
				"below a generated Antigravity file",
				map[string]string{generatedRevisionOne: "package proto\n"}, map[string]string{generatedRevisionOne + "/x": "below it"},
				generatedRevisionOne + "/x", "written by release/go, lies below the file " + generatedRevisionOne + " written by generated",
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

	t.Run("an empty generated directory is accepted", func(t *testing.T) {
		fx := newModuleFixture(t)
		fx.inputs.Generated = check.Dir{Name: "generated", FS: fstest.MapFS{}}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireNoProblems(t, problems)
		if !slices.Contains(namesOf(files), "go.mod") {
			t.Errorf("files = %v", namesOf(files))
		}
	})

	t.Run("a path written by both the sources and the generated tree is refused", func(t *testing.T) {
		tests := []struct {
			name      string
			generated map[string]string
			sources   map[string]string
			path      string
		}{
			{
				"under the schema catalogue",
				map[string]string{"ergaleia/schemacatalogue/v1/load.go": "package generated\n"},
				map[string]string{"ergaleia/schemacatalogue/v1/load.go": "package source\n"},
				"ergaleia/schemacatalogue/v1/load.go",
			},
			{
				"under the Antigravity directory",
				map[string]string{generatedRevisionOne: "package proto\n"},
				map[string]string{generatedRevisionOne: "package source\n"},
				generatedRevisionOne,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				fx := newModuleFixture(t)
				fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(tt.generated)}
				fx.inputs.Sources = check.Dir{Name: "release/go", FS: tree(tt.sources)}

				files, problems := check.AssembleGoModule(fx.inputs)

				requireOneProblem(t, problems, tt.path, "written by both generated and release/go")
				if files != nil {
					t.Errorf("returned %d files alongside a problem", len(files))
				}
			})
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

	t.Run("an image that cannot be used", func(t *testing.T) {
		withoutEntries := catalogueFileWith(func(catalogue, _ *descriptorpb.DescriptorProto) { catalogue.Field = nil })
		laterVersionsString := catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) { e.Field[6] = stringField("later_versions", 7) })
		laterVersionsRepeated := catalogueFileWith(func(_, e *descriptorpb.DescriptorProto) {
			e.Field[6].Label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
		})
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
			{"later_versions as a string", marshalSet(t, laterVersionsString, vendorFile()), "field later_versions is not a singular bool"},
			{"later_versions as a repeated bool", marshalSet(t, laterVersionsRepeated, vendorFile()), "field later_versions is not a singular bool"},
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
			"a string where later_versions is a bool": "entries {\n  later_versions: \"yes\"\n}\n",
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
		fx.inputs.Generated = check.Dir{Name: "generated", FS: tree(map[string]string{"ergaleia/schemacatalogue/v1/load.go": "package s\n"})}
		fx.inputs.Catalogue = check.File{Name: "catalogue.txtpb", Data: []byte("bogus: 1\n")}

		files, problems := check.AssembleGoModule(fx.inputs)

		requireProblemsInAnyOrder(t, problems,
			toolModName+": has no go directive",
			"ergaleia/schemacatalogue/v1/load.go: written by both generated and release/go",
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
