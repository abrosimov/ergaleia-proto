package check

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

const (
	moduleRoot      = "github.com/abrosimov/ergaleia-proto"
	protobufModule  = "google.golang.org/protobuf"
	protoDir        = "proto"
	antigravityDir  = vendorRoot + "/antigravity"
	revisionsDir    = antigravityDir + "/revisions"
	catalogueGoDir  = "ergaleia/schemacatalogue/v1"
	catalogueOut    = catalogueGoDir + "/catalogue.txtpb"
	goPackagePrefix = "go_package_prefix"
)

var excludedFromGo = protoDir + "/" + antigravityDir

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
	if err := setPluginsOut(root, out); err != nil {
		return nil, err
	}
	if err := excludeAntigravity(root); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, fmt.Errorf("encoding the template: %w", err)
	}
	if err := enc.Close(); err != nil {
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

func setPluginsOut(root *yaml.Node, out string) error {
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
	}
	return nil
}

// excludeAntigravity adds an explicit input when the template has none, because buf's default
// input "." cannot carry exclude_paths.
func excludeAntigravity(root *yaml.Node) error {
	inputs := mappingValue(root, "inputs")
	if inputs == nil {
		inputs = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		inputs.Content = append(inputs.Content, mapping("directory", scalar(".")))
		root.Content = append(root.Content, scalar("inputs"), inputs)
	}
	if inputs.Kind != yaml.SequenceNode || len(inputs.Content) == 0 {
		return errors.New("inputs is not a non-empty list")
	}
	for i, input := range inputs.Content {
		if input.Kind != yaml.MappingNode {
			return fmt.Errorf("input %d is not a mapping", i+1)
		}
		excluded := mappingValue(input, "exclude_paths")
		if excluded == nil {
			excluded = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			input.Content = append(input.Content, scalar("exclude_paths"), excluded)
		}
		if excluded.Kind != yaml.SequenceNode {
			return fmt.Errorf("input %d: exclude_paths is not a list", i+1)
		}
		if !slices.ContainsFunc(excluded.Content, func(n *yaml.Node) bool { return n.Value == excludedFromGo }) {
			excluded.Content = append(excluded.Content, scalar(excludedFromGo))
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

func scalar(value string) *yaml.Node {
	n := &yaml.Node{}
	n.SetString(value)
	return n
}

func mapping(key string, value *yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{scalar(key), value}}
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
	problems = append(problems, tree.addDir(in.Generated, rejectAntigravity)...)
	problems = append(problems, tree.addDir(in.Sources, nil)...)

	set, imageProblems := checkedImage(in.Image, in.Catalogue)
	problems = append(problems, imageProblems...)
	var revisions []revisionSet
	if set != nil {
		var revisionProblems []Problem
		revisions, revisionProblems = revisionSets(in.Image.Name, set)
		problems = append(problems, revisionProblems...)
	}
	for _, r := range revisions {
		tree.add(path.Join(revisionsDir, r.name+".binpb"), r.data, "revision "+r.name+" of "+in.Image.Name)
	}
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

func (t *moduleTree) addDir(dir Dir, reject func(name string) string) []Problem {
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
		if reject != nil {
			if what := reject(name); what != "" {
				problems = append(problems, Problem{Where: path.Join(dir.Name, name), What: what})
				return nil
			}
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

func rejectAntigravity(name string) string {
	if strings.HasPrefix(name, antigravityDir+"/") {
		return "generated Go for an Antigravity revision; the generation template must exclude " + excludedFromGo
	}
	return ""
}

type revisionSet struct {
	name string
	data []byte
}

// checkedImage refuses a catalogue that Load in the release would fail to decode.
func checkedImage(image, catalogue File) (*descriptorpb.FileDescriptorSet, []Problem) {
	set, err := decodeImage(image.Data)
	if err != nil {
		return nil, []Problem{{Where: image.Name, What: err.Error()}}
	}
	img, err := imageFromSet(image.Name, set)
	if err != nil {
		return nil, []Problem{{Where: image.Name, What: err.Error()}}
	}
	md, err := catalogueDescriptor(img)
	if err != nil {
		return nil, []Problem{{Where: image.Name, What: err.Error()}}
	}
	if _, err := parseCatalogue(md, catalogue.Data, false); err != nil {
		return nil, []Problem{{Where: catalogue.Name, What: "does not parse as " + string(catalogueMessage) + ": " + err.Error()}}
	}
	return set, nil
}

func revisionSets(imageName string, set *descriptorpb.FileDescriptorSet) ([]revisionSet, []Problem) {
	var problems []Problem
	roots := make(map[string][]string)
	for _, f := range set.GetFile() {
		rest, ok := strings.CutPrefix(f.GetName(), antigravityDir+"/")
		if !ok {
			continue
		}
		revision, _, inRevision := strings.Cut(rest, "/")
		if !inRevision || !isPathSegment(revision) {
			problems = append(problems, Problem{Where: imageName, What: fmt.Sprintf("file %s is not inside a revision directory of %s", f.GetName(), antigravityDir)})
			continue
		}
		roots[revision] = append(roots[revision], f.GetName())
	}
	if len(roots) == 0 && len(problems) == 0 {
		problems = append(problems, Problem{Where: imageName, What: "holds no revision under " + antigravityDir})
	}
	if len(problems) > 0 {
		return nil, problems
	}

	byName := filesByName(set)
	revisions := make([]revisionSet, 0, len(roots))
	for _, name := range slices.Sorted(maps.Keys(roots)) {
		data, err := closureSet(byName, roots[name])
		if err != nil {
			problems = append(problems, Problem{Where: imageName, What: fmt.Sprintf("revision %s: %v", name, err)})
			continue
		}
		revisions = append(revisions, revisionSet{name: name, data: data})
	}
	return revisions, problems
}

// closureSet drops source info, as protoc-gen-go does for the descriptors it embeds.
func closureSet(byName map[string]*descriptorpb.FileDescriptorProto, roots []string) ([]byte, error) {
	var ordered []*descriptorpb.FileDescriptorProto
	visited := make(map[string]bool)
	var visit func(name string) error
	visit = func(name string) error {
		if visited[name] {
			return nil
		}
		visited[name] = true
		f, ok := byName[name]
		if !ok {
			return fmt.Errorf("dependency %s is not in the image", name)
		}
		for _, dep := range f.GetDependency() {
			if err := visit(dep); err != nil {
				return err
			}
		}
		ordered = append(ordered, contractOnly(f))
		return nil
	}
	for _, root := range roots {
		if err := visit(root); err != nil {
			return nil, err
		}
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(&descriptorpb.FileDescriptorSet{File: ordered})
	if err != nil {
		return nil, fmt.Errorf("encoding the descriptor set: %w", err)
	}
	return data, nil
}
