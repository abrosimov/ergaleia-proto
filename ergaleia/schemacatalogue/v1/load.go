package schemacataloguev1

import (
	_ "embed"
	"fmt"

	"google.golang.org/protobuf/encoding/prototext"
)

//go:embed catalogue.txtpb
var catalogueText []byte

// Load decodes the catalogue released with this module version.
func Load() (*Catalogue, error) {
	var c Catalogue
	if err := prototext.Unmarshal(catalogueText, &c); err != nil {
		return nil, fmt.Errorf("decoding the embedded catalogue: %w", err)
	}
	return &c, nil
}
