// Package antigravity holds the schema revisions of Antigravity (agy)
// conversations as protobuf descriptors, one per revision directory of
// proto/ergaleia/third_party/antigravity. Each revision carries its files and
// their dependencies; decode its messages with dynamicpb. The catalogue in
// ergaleia/schemacatalogue/v1 names the revision and messages for each agy
// version.
package antigravity

import (
	"embed"
	"fmt"
	"path"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

const revisionsDir = "revisions"

//go:embed revisions/*.binpb
var revisions embed.FS

// Revisions returns the names of the embedded revisions, such as "v1_6_4", sorted.
func Revisions() []string {
	entries, err := revisions.ReadDir(revisionsDir)
	if err != nil {
		panic(fmt.Sprintf("reading the embedded revisions: %v", err))
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, strings.TrimSuffix(e.Name(), ".binpb"))
	}
	return names
}

// Files returns a new registry holding the files of revision and their
// dependencies, independent of protoregistry.GlobalFiles.
func Files(revision string) (*protoregistry.Files, error) {
	if !slices.Contains(Revisions(), revision) {
		return nil, fmt.Errorf("unknown Antigravity schema revision %q", revision)
	}
	data, err := revisions.ReadFile(path.Join(revisionsDir, revision+".binpb"))
	if err != nil {
		return nil, fmt.Errorf("reading revision %s: %w", revision, err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("decoding revision %s: %w", revision, err)
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		return nil, fmt.Errorf("building the descriptors of revision %s: %w", revision, err)
	}
	return files, nil
}
