package http

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	openapi "visaflow/backend/core/internal/transport/http/generated"

	"github.com/getkin/kin-openapi/openapi3"
)

const syntheticDocumentID = "11111111-1111-4111-8111-111111111111"

type fixtureEnvelope[T any] struct {
	Summary string `json:"summary"`
	Value   T      `json:"value"`
}

func TestMVP1OpenAPIExamplesAndFixtures(t *testing.T) {
	spec, err := openapi.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(t.Context()); err != nil {
		t.Fatalf("validate embedded public OpenAPI: %v", err)
	}

	authFixtures := readJSON[map[string]any](t, repositoryPath(t, "frontend/src/mocks/auth-fixtures.json"))
	for key, example := range map[string]string{
		"request": "LocalMockAuthRequest", "session": "SyntheticAuthSession", "unauthorized": "UnauthorizedProblem",
	} {
		if !reflect.DeepEqual(authFixtures[key], spec.Components.Examples[example].Value.Value) {
			t.Errorf("mock auth fixture %q differs from OpenAPI example %q", key, example)
		}
	}

	for schema, file := range map[string]string{
		"ExtractedFieldsDraft": "extracted-fields.example.json",
		"CheckResult":          "checks.example.json",
		"Problem":              "consent-required.example.json",
	} {
		fixture := loadFixture[any](t, file)
		if err := spec.Components.Schemas[schema].Value.VisitJSON(fixture.Value); err != nil {
			t.Errorf("fixture %s does not match %s: %v", file, schema, err)
		}
	}

	consent := spec.Paths.Find("/applications/{applicationId}/documents/upload-requests").Post.
		Responses.Status(409).Value.Content["application/problem+json"].Examples["consentRequired"].Value.Value
	if !reflect.DeepEqual(consent, loadFixture[any](t, "consent-required.example.json").Value) {
		t.Error("upload error example differs from the consent fixture")
	}
}

func TestMVP1ProcessorContract(t *testing.T) {
	spec, err := openapi3.NewLoader().LoadFromFile(repositoryPath(t, "api/processor/openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := spec.Validate(t.Context()); err != nil {
		t.Fatalf("validate processor DTOs: %v", err)
	}

	job := spec.Components.Schemas["ProcessingJob"].Value
	callback := spec.Components.Schemas["ProcessingCallback"].Value
	jobExample := job.Example.(map[string]any)
	callbackExample := callback.Example.(map[string]any)
	for _, field := range []string{"version", "jobId", "documentId"} {
		if jobExample[field] != callbackExample[field] {
			t.Errorf("job and callback have different %s", field)
		}
	}
	if jobExample["documentId"] != syntheticDocumentID {
		t.Error("job example does not identify the synthetic passport fixture")
	}
	passport, err := os.Stat(fixturePath(t, "passport.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if jobExample["sizeBytes"] != float64(passport.Size()) {
		t.Errorf("job sizeBytes = %v, want %d", jobExample["sizeBytes"], passport.Size())
	}
	result := callbackExample["result"].(map[string]any)
	fields := make(map[string]string)
	for _, item := range result["fields"].([]any) {
		field := item.(map[string]any)
		fields[field["key"].(string)] = field["value"].(string)
	}
	if want := loadJSON[map[string]string](t, "expected-fields.json"); !reflect.DeepEqual(fields, want) {
		t.Errorf("processor output fields = %v, want %v", fields, want)
	}

	jobWithURL := maps.Clone(jobExample)
	jobWithURL["objectKey"] = "https://example.invalid/passport.pdf"
	if err := job.VisitJSON(jobWithURL); err == nil {
		t.Error("job accepts an absolute URL in place of its object key")
	}

	for _, tc := range []struct {
		name   string
		result map[string]any
		valid  bool
	}{
		{"started", map[string]any{"status": "started"}, true},
		{"rejected", map[string]any{"status": "rejected", "rejectionCode": "corrupt_pdf"}, true},
		{"failed", map[string]any{"status": "failed", "failureCode": "timeout"}, true},
		{"wrong code", map[string]any{"status": "failed", "rejectionCode": "corrupt_pdf"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{
				"version": callbackExample["version"], "jobId": callbackExample["jobId"],
				"documentId": callbackExample["documentId"], "result": tc.result,
			}
			if err := callback.VisitJSON(payload); (err == nil) != tc.valid {
				t.Errorf("callback schema validation error = %v, want valid = %t", err, tc.valid)
			}
		})
	}
}

func TestMVP1PassportFixturesMatchGeneratedContract(t *testing.T) {
	extracted := loadFixture[openapi.ExtractedFieldsDraft](t, "extracted-fields.example.json")
	checks := loadFixture[openapi.CheckResult](t, "checks.example.json")
	problem := loadFixture[openapi.Problem](t, "consent-required.example.json")
	expected := loadJSON[map[string]string](t, "expected-fields.json")

	if extracted.Value.DocumentId.String() != syntheticDocumentID {
		t.Fatalf("extracted document ID = %q, want %q", extracted.Value.DocumentId, syntheticDocumentID)
	}
	if extracted.Value.Revision < 1 {
		t.Fatalf("extracted revision = %d, want a positive revision", extracted.Value.Revision)
	}
	if !extracted.Value.OcrOutcome.Valid() {
		t.Fatalf("invalid OCR outcome %q", extracted.Value.OcrOutcome)
	}
	if extracted.Value.SavedAt.IsZero() {
		t.Fatal("extracted fixture has no savedAt timestamp")
	}
	if extracted.Value.ConfirmedAt != nil {
		t.Fatal("pre-confirmation fixture unexpectedly has confirmedAt")
	}
	if len(extracted.Value.Fields) != len(expected) {
		t.Fatalf("extracted field count = %d, want %d", len(extracted.Value.Fields), len(expected))
	}

	seen := make(map[string]bool, len(extracted.Value.Fields))
	for _, field := range extracted.Value.Fields {
		if seen[field.Key] {
			t.Fatalf("duplicate extracted field %q", field.Key)
		}
		seen[field.Key] = true

		want, ok := expected[field.Key]
		if !ok {
			t.Fatalf("unexpected extracted field %q", field.Key)
		}
		if field.Value == nil || *field.Value != want {
			t.Fatalf("field %q value = %v, want %q", field.Key, field.Value, want)
		}
		if field.Label == "" {
			t.Fatalf("field %q has an empty label", field.Key)
		}
		if !field.Source.Valid() {
			t.Fatalf("field %q has invalid source %q", field.Key, field.Source)
		}
		if field.Confidence == nil || *field.Confidence < 0 || *field.Confidence > 1 {
			t.Fatalf("field %q confidence = %v, want a value in [0,1]", field.Key, field.Confidence)
		}
	}

	if !checks.Value.Status.Valid() {
		t.Fatalf("invalid check status %q", checks.Value.Status)
	}
	if checks.Value.Stale {
		t.Fatal("fresh synthetic check fixture is marked stale")
	}
	if checks.Value.Disclaimer == "" {
		t.Fatal("check fixture has no disclaimer")
	}
	if len(checks.Value.Items) != 1 {
		t.Fatalf("check count = %d, want 1", len(checks.Value.Items))
	}
	if checks.Value.Summary.Critical != 0 || checks.Value.Summary.Warning != 0 ||
		checks.Value.Summary.Passed != 1 || checks.Value.Summary.NotChecked != 0 {
		t.Fatalf("unexpected check summary: %+v", checks.Value.Summary)
	}

	check := checks.Value.Items[0]
	if !check.Level.Valid() || !check.Scope.Valid() {
		t.Fatalf("invalid check enum values: level=%q scope=%q", check.Level, check.Scope)
	}
	if len(check.DocumentIds) != 1 || check.DocumentIds[0].String() != syntheticDocumentID {
		t.Fatalf("check document IDs = %v, want [%s]", check.DocumentIds, syntheticDocumentID)
	}
	if len(check.FieldKeys) != 1 || check.FieldKeys[0] != "documentNumber" {
		t.Fatalf("check field keys = %v, want [documentNumber]", check.FieldKeys)
	}

	if problem.Value.Status != 409 || problem.Value.Code != "CONSENT_REQUIRED" {
		t.Fatalf("unexpected consent problem: status=%d code=%q", problem.Value.Status, problem.Value.Code)
	}
	if problem.Value.Type == "" || problem.Value.Title == "" || problem.Value.RequestId == "" {
		t.Fatalf("consent problem is incomplete: %+v", problem.Value)
	}

	passport, err := os.Stat(fixturePath(t, "passport.pdf"))
	if err != nil {
		t.Fatalf("stat synthetic passport: %v", err)
	}
	if passport.Size() == 0 {
		t.Fatal("synthetic passport is empty")
	}
}

func loadFixture[T any](t *testing.T, name string) fixtureEnvelope[T] {
	t.Helper()
	envelope := loadJSON[fixtureEnvelope[T]](t, name)
	if envelope.Summary == "" {
		t.Fatalf("fixture %s has an empty summary", name)
	}
	return envelope
}

func loadJSON[T any](t *testing.T, name string) T {
	t.Helper()
	return readJSON[T](t, fixturePath(t, name))
}

func readJSON[T any](t *testing.T, filename string) T {
	t.Helper()
	file, err := os.Open(filename)
	if err != nil {
		t.Fatalf("open fixture %s: %v", filename, err)
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()

	var value T
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decode fixture %s: %v", filename, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		t.Fatalf("fixture %s has trailing JSON data", filename)
	}
	return value
}

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	return repositoryPath(t, filepath.Join("api", "fixtures", "mvp1", "passport", name))
}

func repositoryPath(t *testing.T, name string) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve contract test path")
	}
	repositoryRoot := filepath.Clean(filepath.Join(filepath.Dir(currentFile), "..", "..", "..", "..", ".."))
	return filepath.Join(repositoryRoot, name)
}
