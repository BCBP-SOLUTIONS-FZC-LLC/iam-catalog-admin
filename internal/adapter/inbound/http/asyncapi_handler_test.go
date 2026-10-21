package http

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minimalAsyncAPISpec is a real AsyncAPI 3.0 fragment that exercises all
// rendering branches in asyncapi_handler.go (messages, schemas, examples).
var minimalAsyncAPISpec = []byte(`asyncapi: "3.0.0"
info:
  title: "Test Catalog Events"
  version: "1.0.0"
  description: "A test service that publishes one event."
components:
  messages:
    DepartmentCatalogChanged:
      name: DepartmentCatalogChanged
      title: "Department Catalog Changed"
      summary: "A department was created, renamed, or retired."
      payload:
        $ref: "#/components/schemas/DepartmentCatalogChangedPayload"
      examples:
        - name: DepartmentRetiredExample
          summary: "An operator retired ENGINEERING."
          payload:
            id: "019432de-0000-7000-8000-000000000001"
            type: "DepartmentCatalogChanged"
            source: "iam-catalog-admin"
            specversion: "1.0"
            time: "2026-09-21T00:00:00Z"
            subject: "departments"
            data:
              department_id: "d1e2f3a4-b5c6-7890-abcd-ef1234567890"
              code: "ENGINEERING"
              change_type: "retired"
  schemas:
    DepartmentCatalogChangedPayload:
      type: object
      description: "Platform-events envelope."
      required:
        - id
        - type
        - source
        - data
      properties:
        id:
          type: string
          format: uuid
          description: "UUID v7 event identifier."
        type:
          type: string
          const: "DepartmentCatalogChanged"
          description: "Event type discriminator."
        source:
          type: string
          const: "iam-catalog-admin"
          description: "URI-reference identifying the producer."
        specversion:
          type: string
          const: "1.0"
          description: "CloudEvents specversion."
        data:
          $ref: "#/components/schemas/DepartmentCatalogChangedData"
    DepartmentCatalogChangedData:
      type: object
      description: "Event-specific payload."
      required:
        - department_id
        - code
        - change_type
      properties:
        department_id:
          type: string
          format: uuid
          description: "UUID of the department."
        code:
          type: string
          description: "Immutable department code."
          examples:
            - "ENGINEERING"
        change_type:
          type: string
          description: "Discriminates the kind of write."
          enum:
            - created
            - renamed
            - retired
`)

func TestParseAsyncCatalogSpec_Valid(t *testing.T) {
	// Reset the sync.Once so each test gets a fresh parse.
	asyncSpecOnce = sync.Once{}

	spec, err := parseAsyncCatalogSpec(minimalAsyncAPISpec)
	require.NoError(t, err)
	require.NotNil(t, spec)

	assert.Equal(t, "3.0.0", spec.AsyncAPI)
	assert.Equal(t, "Test Catalog Events", spec.Info.Title)
	assert.Equal(t, "1.0.0", spec.Info.Version)
	assert.NotEmpty(t, spec.Info.Description)

	require.Len(t, spec.Components.Messages, 1)
	msg, ok := spec.Components.Messages["DepartmentCatalogChanged"]
	require.True(t, ok)
	assert.Equal(t, "Department Catalog Changed", msg.Title)
	assert.NotEmpty(t, msg.Summary)
	assert.Equal(t, "#/components/schemas/DepartmentCatalogChangedPayload", msg.Payload.Ref)
	require.Len(t, msg.Examples, 1)
	assert.Equal(t, "DepartmentRetiredExample", msg.Examples[0].Name)

	require.Len(t, spec.Components.Schemas, 2)
	payload, ok := spec.Components.Schemas["DepartmentCatalogChangedPayload"]
	require.True(t, ok)
	assert.Equal(t, []string{"id", "type", "source", "data"}, payload.Required)
	assert.Contains(t, payload.Properties, "id")
	assert.Contains(t, payload.Properties, "type")

	data, ok := spec.Components.Schemas["DepartmentCatalogChangedData"]
	require.True(t, ok)
	ct := data.Properties["change_type"]
	assert.Equal(t, []string{"created", "renamed", "retired"}, ct.Enum)
}

func TestParseAsyncCatalogSpec_InvalidYAML(t *testing.T) {
	asyncSpecOnce = sync.Once{}
	_, err := parseAsyncCatalogSpec([]byte(":\tinvalid: yaml: [\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse AsyncAPI spec")
}

func TestRenderAsyncCatalogPage_ContainsKeyContent(t *testing.T) {
	asyncSpecOnce = sync.Once{}
	spec, err := parseAsyncCatalogSpec(minimalAsyncAPISpec)
	require.NoError(t, err)

	var buf bytes.Buffer
	renderAsyncCatalogPage(&buf, spec, "dev")
	html := buf.String()

	// Header content
	assert.Contains(t, html, "Test Catalog Events")
	assert.Contains(t, html, "1.0.0")
	assert.Contains(t, html, "dev")

	// Navigation links
	assert.Contains(t, html, "/asyncapi.yaml")
	assert.Contains(t, html, "/swagger/index.html")

	// Event section
	assert.Contains(t, html, "Department Catalog Changed")
	assert.Contains(t, html, "PUBLISH")
	assert.Contains(t, html, "A department was created, renamed, or retired.")

	// Example block
	assert.Contains(t, html, "DepartmentRetiredExample")
	assert.Contains(t, html, "retired")

	// Schema section
	assert.Contains(t, html, "DepartmentCatalogChangedPayload")
	assert.Contains(t, html, "DepartmentCatalogChangedData")

	// Property table content
	assert.Contains(t, html, "department_id")
	assert.Contains(t, html, "change_type")
	assert.Contains(t, html, "required")

	// Enum values
	assert.Contains(t, html, "created")
	assert.Contains(t, html, "renamed")

	// Infra links present
	assert.Contains(t, html, "asyncapi.yaml")
}

func TestRenderAsyncCatalogPage_EmptySpec(t *testing.T) {
	spec := &asyncCatalogSpec{
		AsyncAPI: "3.0.0",
		Info: asyncCatalogInfo{
			Title:   "Empty Service",
			Version: "0.1.0",
		},
	}
	var buf bytes.Buffer
	renderAsyncCatalogPage(&buf, spec, "production")
	html := buf.String()

	assert.Contains(t, html, "Empty Service")
	assert.Contains(t, html, "production")
	assert.Contains(t, html, "This service publishes zero events.")
}

func TestAsyncAPICatalogHandler_ServeHTML(t *testing.T) {
	asyncSpecOnce = sync.Once{}
	gin.SetMode(gin.TestMode)

	h := newAsyncAPICatalogHandler(minimalAsyncAPISpec, "test")
	r := gin.New()
	r.GET("/asyncapi", h.handle)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/asyncapi", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "text/html; charset=utf-8", w.Header().Get("Content-Type"))
	body := w.Body.String()
	assert.Contains(t, body, "Test Catalog Events")
	assert.Contains(t, body, "DepartmentCatalogChanged")
}

func TestAsyncAPICatalogHandler_InvalidSpec_Returns500(t *testing.T) {
	asyncSpecOnce = sync.Once{}
	gin.SetMode(gin.TestMode)

	h := newAsyncAPICatalogHandler([]byte(":\tinvalid\n"), "dev")
	r := gin.New()
	r.GET("/asyncapi", h.handle)

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/asyncapi", nil)
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/problem+json")
	assert.Contains(t, w.Body.String(), "INTERNAL_ERROR")
}

func TestAsyncHelpers(t *testing.T) {
	// asyncMsgName
	assert.Equal(t, "My Title", asyncMsgName(asyncCatalogMessage{Title: "My Title"}, "fallback"))
	assert.Equal(t, "My Name", asyncMsgName(asyncCatalogMessage{Name: "My Name"}, "fallback"))
	assert.Equal(t, "fallback", asyncMsgName(asyncCatalogMessage{}, "fallback"))

	// asyncRefName
	assert.Equal(t, "MySchema", asyncRefName("#/components/schemas/MySchema"))
	assert.Equal(t, "", asyncRefName(""))

	// asyncSanitizeID
	assert.Equal(t, "Hello-World-123", asyncSanitizeID("Hello World 123"))
	assert.Equal(t, "DepartmentCatalogChanged", asyncSanitizeID("DepartmentCatalogChanged"))

	// asyncSortedStrings
	m := map[string]asyncCatalogSchema{"z": {}, "a": {}, "m": {}}
	keys := asyncSortedStrings(m)
	assert.Equal(t, []string{"a", "m", "z"}, keys)

	// asyncSortedProps
	p := map[string]asyncCatalogProp{"z": {}, "a": {}, "m": {}}
	pkeys := asyncSortedProps(p)
	assert.Equal(t, []string{"a", "m", "z"}, pkeys)
}

func TestRenderPropTable_WithConstAndEnum(t *testing.T) {
	schema := asyncCatalogSchema{
		Required: []string{"type", "source"},
		Properties: map[string]asyncCatalogProp{
			"type": {
				Type:        "string",
				Const:       "DepartmentCatalogChanged",
				Description: "Event type discriminator.",
			},
			"source": {
				Type:        "string",
				Const:       "iam-catalog-admin",
				Description: "Producer URI.",
			},
			"change_type": {
				Type:        "string",
				Description: "Kind of write.",
				Enum:        []string{"created", "renamed", "retired"},
			},
			"id": {
				Type:        "string",
				Format:      "uuid",
				Description: "UUID v7.",
			},
		},
	}

	var buf bytes.Buffer
	asyncRenderPropTable(&buf, schema)
	html := buf.String()

	assert.Contains(t, html, "DepartmentCatalogChanged")
	assert.Contains(t, html, "iam-catalog-admin")
	assert.Contains(t, html, "string (uuid)")
	assert.Contains(t, html, "created")
	assert.Contains(t, html, "renamed")
	assert.Contains(t, html, "retired")
	assert.True(t, strings.Count(html, "required") >= 2)
}

func TestRenderSchemaRef_UnknownSchema(t *testing.T) {
	// Should not panic when schema is not found.
	var buf bytes.Buffer
	asyncRenderSchemaRef(&buf, "NonExistent", map[string]asyncCatalogSchema{})
	assert.Empty(t, buf.String())
}

// A schema with no properties renders no table at all (not an empty one).
func TestAsyncRenderPropTable_NoPropertiesRendersNothing(t *testing.T) {
	var w bytes.Buffer
	asyncRenderPropTable(&w, asyncCatalogSchema{})
	assert.Zero(t, w.Len())
}
