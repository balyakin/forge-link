package assets

import "embed"

//go:embed api/openapi.yaml schema/forgelink.schema.json
var FS embed.FS

func OpenAPIYAML() ([]byte, error) {
	return FS.ReadFile("api/openapi.yaml")
}

func ConfigSchemaJSON() ([]byte, error) {
	return FS.ReadFile("schema/forgelink.schema.json")
}
