package check

import (
	"io/fs"
	"strings"

	"google.golang.org/protobuf/reflect/protoregistry"
)

const (
	vendorRoot     = "ergaleia/third_party"
	antigravityDir = vendorRoot + "/antigravity"
)

type Problem struct {
	Where string
	What  string
}

func (p Problem) String() string {
	return p.Where + ": " + p.What
}

type File struct {
	Name string
	Data []byte
}

type Dir struct {
	Name string
	FS   fs.FS
}

type Image struct {
	Name  string
	Files *protoregistry.Files
}

type Release struct {
	Root      Dir
	Catalogue File
}

func isPathSegment(s string) bool {
	return s != "." && s != ".." && fs.ValidPath(s) && !strings.ContainsAny(s, `/\`)
}
