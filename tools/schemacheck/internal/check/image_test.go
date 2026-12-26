package check_test

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

func TestLoadImage(t *testing.T) {
	t.Run("a valid image resolves its messages and keeps its name", func(t *testing.T) {
		img, err := check.LoadImage("head.binpb", marshalSet(t, catalogueFile(), vendorFile()))
		if err != nil {
			t.Fatalf("LoadImage: %v", err)
		}
		if img.Name != "head.binpb" {
			t.Errorf("Name = %q, want head.binpb", img.Name)
		}
		if _, err := img.Files.FindDescriptorByName(stepMessage); err != nil {
			t.Errorf("FindDescriptorByName(%s): %v", stepMessage, err)
		}
	})

	t.Run("empty bytes", func(t *testing.T) {
		if _, err := check.LoadImage("empty.binpb", nil); err == nil {
			t.Fatal("LoadImage(nil) succeeded, want an error")
		}
		if _, err := check.LoadImage("empty.binpb", []byte{}); err == nil {
			t.Fatal("LoadImage(empty) succeeded, want an error")
		}
	})

	t.Run("a descriptor set with no files", func(t *testing.T) {
		if _, err := check.LoadImage("none.binpb", marshalSet(t)); err == nil {
			t.Fatal("LoadImage of an empty set succeeded, want an error")
		}
	})

	t.Run("bytes that are not a protobuf", func(t *testing.T) {
		if _, err := check.LoadImage("garbage.binpb", []byte{0xff, 0xff, 0xff, 0xff, 0xff}); err == nil {
			t.Fatal("LoadImage(garbage) succeeded, want an error")
		}
	})

	t.Run("a truncated image", func(t *testing.T) {
		data := marshalSet(t, catalogueFile(), vendorFile())
		if _, err := check.LoadImage("cut.binpb", data[:len(data)/2]); err == nil {
			t.Fatal("LoadImage(truncated) succeeded, want an error")
		}
	})

	t.Run("an import that no file in the image defines", func(t *testing.T) {
		file := protoFile("ergaleia/a.proto", "a", message{"A", []string{"id"}})
		file.Dependency = []string{"ergaleia/missing.proto"}
		if _, err := check.LoadImage("dangling.binpb", marshalSet(t, file)); err == nil {
			t.Fatal("LoadImage with an unresolved import succeeded, want an error")
		}
	})

	t.Run("a file name repeated in the image", func(t *testing.T) {
		if _, err := check.LoadImage("dup.binpb", marshalSet(t, vendorFile(), vendorFile())); err == nil {
			t.Fatal("LoadImage with a repeated file succeeded, want an error")
		}
	})

	t.Run("buf-specific fields on a file do not stop the load", func(t *testing.T) {
		file := vendorFile()
		file.ProtoReflect().SetUnknown(unknownVarint(8042, 1))
		data, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{catalogueFile(), file}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := check.LoadImage("buf.binpb", data); err != nil {
			t.Fatalf("LoadImage: %v", err)
		}
	})
}
