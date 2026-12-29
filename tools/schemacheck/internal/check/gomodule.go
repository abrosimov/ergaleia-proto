package check

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
	"golang.org/x/mod/modfile"
)

const (
	moduleRoot      = "github.com/abrosimov/ergaleia-proto"
	protobufModule  = "google.golang.org/protobuf"
	catalogueGoDir  = "ergaleia/schemacatalogue/v1"
	catalogueOut    = catalogueGoDir + "/catalogue.txtpb"
	goPackagePrefix = "go_package_prefix"
	goPackage       = "go_package"
	moduleOption    = "module="
)

var majorSuffix *regexp.Regexp

func init() {
	majorSuffix = regexp.MustCompile(`^v([2-9]|[1-9][0-9]+)$`)
}

// ModulePath leaves majors 0 and 1 without a suffix, as Go's semantic import versioning requires.
func ModulePath(v Version) string {
	if v.Major < 2 {
		return moduleRoot
	}
	return fmt.Sprintf("%s/v%d", moduleRoot, v.Major)
}

func GoTemplate(template File, version, out string) ([]byte, []Problem) {
	v, err := ParseTag(version)
	if err != nil {
		return nil, []Problem{{Where: "version", What: err.Error()}}
	}
	data, err := goTemplate(template.Data, ModulePath(v), out)
	if err != nil {
		return nil, []Problem{{Where: template.Name, What: err.Error()}}
	}
	return data, nil
}

func goTemplate(data []byte, modulePath, out string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("does not parse as YAML: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("is not a YAML mapping")
	}
	root := doc.Content[0]

	if v := mappingValue(root, "version"); v == nil || v.Value != "v2" {
		return nil, errors.New("is not a buf generation template of version v2")
	}
	if err := setGoPackagePrefix(root, modulePath); err != nil {
		return nil, err
	}
	if err := setGoPackages(root, modulePath); err != nil {
		return nil, err
	}
	if err := setPlugins(root, modulePath, out); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	// -1, not 0: the emitter turns a width of 0 into 80 and wraps long scalars.
	dumper, err := yaml.NewDumper(&buf, yaml.WithV3Defaults(), yaml.WithIndent(2), yaml.WithLineWidth(-1))
	if err != nil {
		return nil, fmt.Errorf("configuring the template encoder: %w", err)
	}
	if err := dumper.Dump(&doc); err != nil {
		return nil, fmt.Errorf("encoding the template: %w", err)
	}
	if err := dumper.Close(); err != nil {
		return nil, fmt.Errorf("encoding the template: %w", err)
	}
	return buf.Bytes(), nil
}

func setGoPackagePrefix(root *yaml.Node, modulePath string) error {
	overrides := mappingValue(mappingValue(root, "managed"), "override")
	if overrides == nil || overrides.Kind != yaml.SequenceNode {
		return errors.New("has no managed.override list")
	}
	var found bool
	for _, o := range overrides.Content {
		if option := mappingValue(o, "file_option"); option == nil || option.Value != goPackagePrefix {
			continue
		}
		value := mappingValue(o, "value")
		if value == nil || value.Kind != yaml.ScalarNode {
			return fmt.Errorf("managed.override %s has no scalar value", goPackagePrefix)
		}
		value.SetString(modulePath)
		found = true
	}
	if !found {
		return fmt.Errorf("has no managed.override of %s", goPackagePrefix)
	}
	return nil
}

// setGoPackages moves each go_package override into the release's module path, so that a /vN
// release keeps the packages the overrides name.
func setGoPackages(root *yaml.Node, modulePath string) error {
	for _, o := range mappingValue(mappingValue(root, "managed"), "override").Content {
		if option := mappingValue(o, "file_option"); option == nil || option.Value != goPackage {
			continue
		}
		value := mappingValue(o, "value")
		if value == nil || value.Kind != yaml.ScalarNode {
			return fmt.Errorf("managed.override %s has no scalar value", goPackage)
		}
		rel, ok := packageInModule(value.Value)
		if !ok {
			return fmt.Errorf("managed.override %s %q is not a package of %s", goPackage, value.Value, moduleRoot)
		}
		value.SetString(path.Join(modulePath, rel))
	}
	return nil
}

// packageInModule accepts the module path with or without a major version suffix, so that the
// output of GoTemplate is a valid input to it.
func packageInModule(importPath string) (string, bool) {
	rest, ok := strings.CutPrefix(importPath, moduleRoot)
	if !ok {
		return "", false
	}
	if rest == "" {
		return "", true
	}
	rest, ok = strings.CutPrefix(rest, "/")
	if !ok || rest == "" {
		return "", false
	}
	for segment := range strings.SplitSeq(rest, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", false
		}
	}
	first, after, _ := strings.Cut(rest, "/")
	if majorSuffix.MatchString(first) {
		rest = after
	}
	return rest, true
}

func setPlugins(root *yaml.Node, modulePath, out string) error {
	plugins := mappingValue(root, "plugins")
	if plugins == nil || plugins.Kind != yaml.SequenceNode || len(plugins.Content) == 0 {
		return errors.New("has no plugins")
	}
	for i, p := range plugins.Content {
		value := mappingValue(p, "out")
		if value == nil || value.Kind != yaml.ScalarNode {
			return fmt.Errorf("plugin %d has no scalar out", i+1)
		}
		value.SetString(out)
		if err := setModuleOption(mappingValue(p, "opt"), modulePath); err != nil {
			return fmt.Errorf("plugin %d: %w", i+1, err)
		}
	}
	return nil
}

// setModuleOption rewrites module=, which protoc-gen-go strips from each Go package to place its
// files: left at the unsuffixed path, a /vN release would land under a vN directory.
func setModuleOption(opt *yaml.Node, modulePath string) error {
	if opt == nil {
		return nil
	}
	values := []*yaml.Node{opt}
	if opt.Kind == yaml.SequenceNode {
		values = opt.Content
	}
	for _, v := range values {
		if v.Kind != yaml.ScalarNode {
			return errors.New("opt is neither a string nor a list of strings")
		}
		parts := strings.Split(v.Value, ",")
		changed := false
		for j, part := range parts {
			if strings.HasPrefix(part, moduleOption) {
				parts[j] = moduleOption + modulePath
				changed = true
			}
		}
		if changed {
			v.SetString(strings.Join(parts, ","))
		}
	}
	return nil
}

func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

type GoModuleInputs struct {
	Version   string
	Generated Dir
	Sources   Dir
	Image     File
	Catalogue File
	// ToolGoMod is schemacheck's own go.mod: the release takes its go directive and protobuf version.
	ToolGoMod File
}

// AssembleGoModule returns the release module's files, sorted by path.
func AssembleGoModule(in GoModuleInputs) ([]File, []Problem) {
	v, err := ParseTag(in.Version)
	if err != nil {
		return nil, []Problem{{Where: "version", What: err.Error()}}
	}

	var problems []Problem
	goMod, err := releaseGoMod(ModulePath(v), in.ToolGoMod.Data)
	if err != nil {
		problems = append(problems, Problem{Where: in.ToolGoMod.Name, What: err.Error()})
	}

	tree := moduleTree{origin: make(map[string]string)}
	tree.add("go.mod", goMod, "go.mod of the release")
	problems = append(problems, tree.addDir(in.Generated)...)
	problems = append(problems, tree.addDir(in.Sources)...)
	problems = append(problems, checkedCatalogue(in.Image, in.Catalogue)...)
	tree.add(catalogueOut, in.Catalogue.Data, in.Catalogue.Name)

	slices.SortFunc(tree.files, func(a, b File) int { return strings.Compare(a.Name, b.Name) })
	problems = append(problems, tree.problems...)
	problems = append(problems, tree.nestedUnderFiles()...)
	if len(problems) > 0 {
		return nil, problems
	}
	return tree.files, nil
}

func releaseGoMod(modulePath string, toolGoMod []byte) ([]byte, error) {
	tool, err := modfile.ParseLax("go.mod", toolGoMod, nil)
	if err != nil {
		return nil, fmt.Errorf("does not parse as go.mod: %w", err)
	}
	if tool.Go == nil {
		return nil, errors.New("has no go directive")
	}
	i := slices.IndexFunc(tool.Require, func(r *modfile.Require) bool { return r.Mod.Path == protobufModule })
	if i < 0 {
		return nil, fmt.Errorf("does not require %s", protobufModule)
	}

	release := new(modfile.File)
	if err := release.AddModuleStmt(modulePath); err != nil {
		return nil, fmt.Errorf("setting the module path: %w", err)
	}
	if err := release.AddGoStmt(tool.Go.Version); err != nil {
		return nil, fmt.Errorf("setting the go directive: %w", err)
	}
	release.AddNewRequire(protobufModule, tool.Require[i].Mod.Version, false)
	return modfile.Format(release.Syntax), nil
}

type moduleTree struct {
	files    []File
	origin   map[string]string
	problems []Problem
}

func (t *moduleTree) add(name string, data []byte, from string) {
	if first, taken := t.origin[name]; taken {
		t.problems = append(t.problems, Problem{Where: name, What: fmt.Sprintf("written by both %s and %s", first, from)})
		return
	}
	t.origin[name] = from
	t.files = append(t.files, File{Name: name, Data: data})
}

func (t *moduleTree) nestedUnderFiles() []Problem {
	var problems []Problem
	for _, f := range t.files {
		for dir := path.Dir(f.Name); dir != "."; dir = path.Dir(dir) {
			if from, isFile := t.origin[dir]; isFile {
				problems = append(problems, Problem{
					Where: f.Name,
					What:  fmt.Sprintf("written by %s, lies below the file %s written by %s", t.origin[f.Name], dir, from),
				})
			}
		}
	}
	return problems
}

func (t *moduleTree) addDir(dir Dir) []Problem {
	var problems []Problem
	err := fs.WalkDir(dir.FS, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			problems = append(problems, Problem{Where: path.Join(dir.Name, name), What: "is not a regular file"})
			return nil
		}
		data, err := fs.ReadFile(dir.FS, name)
		if err != nil {
			return err
		}
		t.add(name, data, dir.Name)
		return nil
	})
	if err != nil {
		problems = append(problems, Problem{Where: dir.Name, What: "cannot read: " + err.Error()})
	}
	return problems
}

// checkedCatalogue refuses a catalogue that Load in the release would fail to decode.
func checkedCatalogue(image, catalogue File) []Problem {
	img, err := LoadImage(image.Name, image.Data)
	if err != nil {
		return []Problem{{Where: image.Name, What: err.Error()}}
	}
	md, err := catalogueDescriptor(img)
	if err != nil {
		return []Problem{{Where: image.Name, What: err.Error()}}
	}
	if _, err := parseCatalogue(md, catalogue.Data, false); err != nil {
		return []Problem{{Where: catalogue.Name, What: "does not parse as " + string(catalogueMessage) + ": " + err.Error()}}
	}
	return nil
}
