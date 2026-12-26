package check

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

// LoadImage accepts a buf image as well as a plain FileDescriptorSet: an image is
// wire-compatible with one, and its buf-specific fields are kept as unknown fields.
func LoadImage(name string, data []byte) (Image, error) {
	set, err := decodeImage(data)
	if err != nil {
		return Image{}, err
	}
	return imageFromSet(name, set)
}

func decodeImage(data []byte) (*descriptorpb.FileDescriptorSet, error) {
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("decoding a binary FileDescriptorSet: %w", err)
	}
	if len(set.GetFile()) == 0 {
		return nil, errors.New("holds no files; expected a binary image from buf build -o <name>.binpb")
	}
	return &set, nil
}

func imageFromSet(name string, set *descriptorpb.FileDescriptorSet) (Image, error) {
	files, err := protodesc.NewFiles(set)
	if err != nil {
		return Image{}, fmt.Errorf("building descriptors: %w", err)
	}
	return Image{Name: name, Files: files}, nil
}
