package events

import (
	"embed"
	"fmt"
)

// EventDepartmentCatalogChanged, EventPlanCatalogChanged, and
// EventRoleCatalogChanged are the event types produced by this service,
// and their Glue schema names in the iam-catalog-events registry.
const (
	EventDepartmentCatalogChanged = "DepartmentCatalogChanged"
	EventPlanCatalogChanged       = "PlanCatalogChanged"
	EventRoleCatalogChanged       = "RoleCatalogChanged"
)

// schemasFS embeds the JSON Schema Draft-07 files schema-gov extract derives
// from api/asyncapi.yaml's payload schemas (CI's `make schema-check` fails
// on drift).
//
//go:embed schemas/*.json
var schemasFS embed.FS

// schemaFiles maps each produced event type to its embedded schema file.
var schemaFiles = map[string]string{
	EventDepartmentCatalogChanged: "schemas/department_catalog_changed.json",
	EventPlanCatalogChanged:       "schemas/plan_catalog_changed.json",
	EventRoleCatalogChanged:       "schemas/role_catalog_changed.json",
}

// ProducedSchemas returns the raw JSON Schema bytes for every produced event,
// keyed by event type / Glue schema name. The Glue codec resolves each one's
// registered version by this exact definition.
func ProducedSchemas() (map[string][]byte, error) {
	out := make(map[string][]byte, len(schemaFiles))
	for name, file := range schemaFiles {
		data, err := schemasFS.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("events: read embedded schema %s: %w", file, err)
		}
		out[name] = data
	}
	return out, nil
}

// ProducedSchemaNames lists every produced event type (Glue schema name).
func ProducedSchemaNames() []string {
	names := make([]string, 0, len(schemaFiles))
	for name := range schemaFiles {
		names = append(names, name)
	}
	return names
}
