package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nexrender/nexrender-cli/internal/api"
	"github.com/nexrender/nexrender-cli/internal/auth"
	"github.com/nexrender/nexrender-cli/internal/clierr"
	"github.com/nexrender/nexrender-cli/internal/config"
	"github.com/nexrender/nexrender-cli/internal/oauth/oauthtest"
)

type memoryCredentials struct {
	token string
}

func (m *memoryCredentials) Get(string) (auth.Credential, error) {
	if m.token == "" {
		return auth.Credential{}, os.ErrNotExist
	}
	return auth.Parse(m.token, "test"), nil
}

func (m *memoryCredentials) Set(_ string, token string) (string, error) {
	m.token = token
	return "test", nil
}

func (m *memoryCredentials) Delete(string) error {
	m.token = ""
	return nil
}

func testState(t *testing.T, server string, input io.Reader) (*State, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, stderr bytes.Buffer
	store := &config.Store{Path: filepath.Join(t.TempDir(), "config.json")}
	cfg := config.Defaults()
	cfg.Profiles[config.DefaultProfile] = config.Profile{Server: server}
	if err := store.Save(cfg); err != nil {
		t.Fatal(err)
	}
	return &State{
		In:         input,
		Out:        &out,
		Err:        &stderr,
		Timeout:    0,
		AutoJSON:   false,
		Config:     store,
		Credential: &memoryCredentials{token: "test-token"},
	}, &out, &stderr
}

func TestJobListUsesV2AndBearerAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/jobs" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"id":"job-1","status":"queued","outputUrl":null,"templateId":"tpl-1"}]`)
	}))
	defer server.Close()
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"--json", "job", "list"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), `"job-1"`) {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestJobListStillAcceptsSortAndTagsButSendsNeither(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[{"id":"job-1","status":"queued"}]`)
	}))
	defer server.Close()
	state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	code := Execute(context.Background(), state, []string{"--json", "job", "list", "--sort", "newest_first", "--tags", "a,b"})
	if code != 0 {
		t.Fatalf("exit = %d, output = %s, stderr = %s", code, out.String(), stderr.String())
	}
	if strings.Contains(query, "sort") || strings.Contains(query, "tags") {
		t.Fatalf("query = %q", query)
	}
	var envelope struct {
		OK   bool
		Data []map[string]any
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || !envelope.OK || len(envelope.Data) != 1 {
		t.Fatalf("stdout is not the job list: %v %s", err, out.String())
	}
	if stderr.Len() == 0 {
		t.Fatal("no note on stderr that the flags have no effect")
	}
}

func TestJobListUnknownStateIsAValidationFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"Validation failed","details":[{"field":"states","message":"Invalid state provided"}]}`)
	}))
	defer server.Close()
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	code := Execute(context.Background(), state, []string{"--json", "job", "list", "--states", "processing"})
	if code != clierr.ExitValidation {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	var envelope struct {
		Error clierr.Error
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error.Code != "api_validation_failed" || envelope.Error.Hint == "" {
		t.Fatalf("error = %+v", envelope.Error)
	}
}

func TestTemplateRenamePrintsTheRenamedTemplate(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/v2/templates/tpl-1" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&sent)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"template":{"id":"tpl-1","displayName":"New","status":"uploaded","layers":[{"layerName":"Title","composition":"Main"}]}}`)
	}))
	defer server.Close()
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"--json", "template", "rename", "tpl-1", "New"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if sent["displayName"] != "New" {
		t.Fatalf("sent = %v", sent)
	}
	var envelope struct {
		Data map[string]any
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data["id"] != "tpl-1" || envelope.Data["displayName"] != "New" {
		t.Fatalf("data = %v", envelope.Data)
	}
}

func TestBatchSubmitKeepsBatchIDAndAcceptsReplay(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v2/batches" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"batchId":"01ARZ3NDEKTSV4RRFFQ69G5FAV","status":"replayed","totalJobs":1,"successCount":1,"jobs":[{"index":0,"id":"01ARZ3NDEKTSV4RRFFQ69G5FA0","status":"queued","outputUrl":"https://out.example.test/a.mp4"}]}`)
	}))
	defer server.Close()
	batch := `{"batchId":"01ARZ3NDEKTSV4RRFFQ69G5FAV","jobs":[{"template":{"id":"01ARZ3NDEKTSV4RRFFQ69G5FAW","composition":"Main"},"batchItemId":"hero"}]}`
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(batch))
	if code := Execute(context.Background(), state, []string{"--json", "batch", "submit"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if sent["batchId"] != "01ARZ3NDEKTSV4RRFFQ69G5FAV" {
		t.Fatalf("batchId was not sent: %v", sent)
	}
	jobs, _ := sent["jobs"].([]any)
	if len(jobs) != 1 || jobs[0].(map[string]any)["batchItemId"] != "hero" {
		t.Fatalf("batchItemId was not sent: %v", sent["jobs"])
	}
	if !strings.Contains(out.String(), `"replayed"`) || !strings.Contains(out.String(), "no new jobs were created") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestBatchReplaySummaryReportsJobsThatStillFailed(t *testing.T) {
	var result api.BatchCreationResponse
	body := `{"batchId":"01ARZ3NDEKTSV4RRFFQ69G5FAV","status":"partial","totalJobs":3,"successCount":2,"jobs":[],"errors":[{"index":2,"error":"Template not found","errorCode":"TEMPLATE_NOT_FOUND"}]}`
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	summary := replaySummary(result)
	if !strings.Contains(summary, "1 could not be created") || !strings.Contains(summary, "2 of 3 jobs exist") {
		t.Fatalf("summary does not report the failure: %q", summary)
	}
	result.Errors = nil
	if summary := replaySummary(result); !strings.Contains(summary, "created the missing jobs (2 of 3 now exist)") {
		t.Fatalf("unexpected summary without errors: %q", summary)
	}
}

func TestTemplateUploadDoesNotForwardBearer(t *testing.T) {
	var uploaded []byte
	uploadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Fatalf("bearer token was forwarded to upload host: %q", got)
		}
		var err error
		uploaded, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer uploadServer.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("missing API authorization for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v2/templates":
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]any{
				"template": map[string]any{
					"id": "tpl-1", "displayName": "Example", "type": "aep", "status": "awaiting_upload", "error": nil,
				},
				"uploadInfo": map[string]any{"url": uploadServer.URL, "method": "PUT", "key": "key", "expiresIn": 3600},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/templates/tpl-1":
			json.NewEncoder(w).Encode(map[string]any{
				"id": "tpl-1", "displayName": "Example", "type": "aep", "status": "uploaded",
				"createdAt": "2026-08-28T00:00:00Z", "updatedAt": "2026-08-28T00:00:01Z",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiServer.Close()

	templatePath := filepath.Join(t.TempDir(), "example.aep")
	if err := os.WriteFile(templatePath, []byte("after-effects-project"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, out, _ := testState(t, apiServer.URL+"/api/v2", strings.NewReader(""))
	code := Execute(context.Background(), state, []string{"--json", "template", "upload", templatePath, "--interval", "1ms", "--wait-timeout", "1s"})
	if code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if string(uploaded) != "after-effects-project" {
		t.Fatalf("uploaded body = %q", uploaded)
	}
}

func TestTemplateUploadTakesLottieFiles(t *testing.T) {
	uploadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Fatalf("bearer token was forwarded to upload host: %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer uploadServer.Close()

	var types []string
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost || r.URL.Path != "/api/v2/templates" {
			http.NotFound(w, r)
			return
		}
		var body struct{ Type string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		types = append(types, body.Type)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]any{
			"template":   map[string]any{"id": "tpl-1", "displayName": "Example", "type": body.Type, "engine": "lottie", "status": "awaiting_upload", "error": nil},
			"uploadInfo": map[string]any{"url": uploadServer.URL, "method": "PUT", "key": "key", "expiresIn": 3600},
		})
	}))
	defer apiServer.Close()

	for _, file := range []string{"example.json", "example.lottie", "example.pdf"} {
		path := filepath.Join(t.TempDir(), file)
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		state, out, _ := testState(t, apiServer.URL+"/api/v2", strings.NewReader(""))
		code := Execute(context.Background(), state, []string{"--json", "template", "upload", path, "--no-wait"})
		if (code == 0) != (file != "example.pdf") {
			t.Fatalf("%s: exit = %d, output = %s", file, code, out.String())
		}
		if code == 0 {
			var envelope struct {
				Data struct {
					ID         string               `json:"id"`
					UploadInfo struct{ URL string } `json:"uploadInfo"`
				}
			}
			if err := json.Unmarshal(out.Bytes(), &envelope); err != nil || envelope.Data.ID != "tpl-1" || envelope.Data.UploadInfo.URL != uploadServer.URL {
				t.Fatalf("%s: output = %s", file, out.String())
			}
		}
	}
	if strings.Join(types, ",") != "json,lottie" {
		t.Fatalf("template types sent = %v", types)
	}
}

func TestTemplateDownloadDownloadsByDefaultWithoutForwardingBearer(t *testing.T) {
	var downloaded bool
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloaded = true
		if got := r.Header.Get("Authorization"); got != "" {
			t.Fatalf("bearer token was forwarded to download host: %q", got)
		}
		io.WriteString(w, "after-effects-project")
	}))
	defer downloadServer.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("missing API authorization for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/templates/tpl-1":
			io.WriteString(w, `{"id":"tpl-1","displayName":"Sponsor Endcard","type":"aep","status":"uploaded","createdAt":"2026-08-28T00:00:00Z","updatedAt":"2026-08-28T00:00:01Z"}`)
		case "/api/v2/templates/tpl-1/download":
			json.NewEncoder(w).Encode(map[string]string{"url": downloadServer.URL})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiServer.Close()

	downloadDir := t.TempDir()
	t.Chdir(downloadDir)
	state, out, _ := testState(t, apiServer.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"--json", "template", "download", "tpl-1"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if !downloaded {
		t.Fatal("presigned download URL was not requested")
	}
	path := filepath.Join(downloadDir, "Sponsor Endcard.aep")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "after-effects-project" {
		t.Fatalf("downloaded body = %q", data)
	}
	if !strings.Contains(out.String(), `"path": "Sponsor Endcard.aep"`) {
		t.Fatalf("download path missing from output: %s", out.String())
	}
}

func TestTemplateDownloadURLFlagDoesNotDownload(t *testing.T) {
	var downloaded bool
	downloadServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloaded = true
		io.WriteString(w, "should-not-download")
	}))
	defer downloadServer.Close()

	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("missing API authorization for %s", r.URL.Path)
		}
		if r.URL.Path != "/api/v2/templates/tpl-1/download" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"url": downloadServer.URL})
	}))
	defer apiServer.Close()

	state, out, _ := testState(t, apiServer.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"--json", "template", "download", "tpl-1", "--url"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if downloaded {
		t.Fatal("--url should not download the template")
	}
	if !strings.Contains(out.String(), downloadServer.URL) {
		t.Fatalf("download URL missing from output: %s", out.String())
	}
}

func TestTemplateDownloadFilename(t *testing.T) {
	tests := []struct {
		name     string
		template api.TemplateV3
		want     string
	}{
		{name: "adds extension", template: api.TemplateV3{Id: "tpl-1", DisplayName: "Sponsor Endcard", Type: "aep"}, want: "Sponsor Endcard.aep"},
		{name: "keeps extension", template: api.TemplateV3{Id: "tpl-1", DisplayName: "Sponsor Endcard.AEP", Type: "aep"}, want: "Sponsor Endcard.AEP"},
		{name: "removes path characters", template: api.TemplateV3{Id: "tpl-1", DisplayName: `Client/Project\Final`, Type: "zip"}, want: "Client_Project_Final.zip"},
		{name: "falls back to id", template: api.TemplateV3{Id: "tpl-1", DisplayName: "...", Type: "mogrt"}, want: "tpl-1.mogrt"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := templateDownloadFilename(test.template); got != test.want {
				t.Fatalf("filename = %q, want %q", got, test.want)
			}
		})
	}
}

func TestTemplateLayersShowCompositionNameInsteadOfID(t *testing.T) {
	var listedLayers, listedCompositions bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("missing API authorization for %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/templates/tpl-1/layers":
			listedLayers = true
			io.WriteString(w, `[{"aeid":7,"composition_id":42,"data":{},"height":100,"in_point":0,"layer_type":"TextLayer","left":0,"name":"Headline","out_point":5,"parent_id":null,"source_comp_id":null,"source_type":null,"start_time":0,"top":0,"width":400}]`)
		case "/api/v3/templates/tpl-1/compositions":
			listedCompositions = true
			io.WriteString(w, `[{"aeid":"42","data":{},"duration":5,"frame_rate":30,"height":1080,"name":"Main","width":1920}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"--json", "template", "layers", "tpl-1"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if !listedLayers || !listedCompositions {
		t.Fatalf("expected layer and composition requests, layers=%t compositions=%t", listedLayers, listedCompositions)
	}
	if !strings.Contains(out.String(), `"composition_name": "Main"`) {
		t.Fatalf("composition name missing from output: %s", out.String())
	}
	if strings.Contains(out.String(), `"composition_id"`) {
		t.Fatalf("composition id should not be shown: %s", out.String())
	}

	humanState, humanOut, _ := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), humanState, []string{"template", "layers", "tpl-1"}); code != 0 {
		t.Fatalf("human output exit = %d, output = %s", code, humanOut.String())
	}
	if !strings.Contains(humanOut.String(), "COMPOSITION NAME") || !strings.Contains(humanOut.String(), "Main") {
		t.Fatalf("composition name missing from human output: %s", humanOut.String())
	}
	if strings.Contains(humanOut.String(), "42") {
		t.Fatalf("composition id should not be shown in human output: %s", humanOut.String())
	}
}

func TestDryRunRejectsPreviewSettingsWithoutCallingAPI(t *testing.T) {
	state, out, _ := testState(t, "http://127.0.0.1:1/api/v2", strings.NewReader(`{"template":{"id":"tpl"},"preview":true,"settings":{"type":"video"}}`))
	code := Execute(context.Background(), state, []string{"--json", "job", "submit", "--dry-run", "--file", "-"})
	if code == 0 {
		t.Fatalf("expected validation failure: %s", out.String())
	}
	if !strings.Contains(out.String(), "preview and settings") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestJobSubmitSendsLottieSettings(t *testing.T) {
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v2/jobs" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"id":"job-1","status":"queued","outputUrl":"https://out.example.test/job-1.zip"}`)
	}))
	defer server.Close()
	job := `{"template":{"id":"tpl","composition":"Main"},"settings":{"type":"lottie","lottie":{"should_encode_images":true,"export_modes":{"standalone":false}}}}`
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(job))
	if code := Execute(context.Background(), state, []string{"--json", "job", "submit"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	settings, _ := sent["settings"].(map[string]any)
	if settings["type"] != "lottie" {
		t.Fatalf("settings.type was not sent: %v", sent)
	}
	lottie, _ := settings["lottie"].(map[string]any)
	modes, _ := lottie["export_modes"].(map[string]any)
	if lottie["should_encode_images"] != true || modes["standalone"] != false {
		t.Fatalf("settings.lottie was not sent as given: %v", settings)
	}
}

func TestSchemaCommandFindsReferencedSchemas(t *testing.T) {
	state, out, _ := testState(t, "https://api.nexrender.com/api/v2", strings.NewReader(""))
	state.Credential = &memoryCredentials{}
	if code := Execute(context.Background(), state, []string{"--json", "schema", "createJob"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), `"JobCreation"`) || !strings.Contains(out.String(), `"POST"`) {
		t.Fatalf("unexpected schema output: %s", out.String())
	}
}

func TestMemoryCredentialDelete(t *testing.T) {
	store := &memoryCredentials{token: "value"}
	if err := store.Delete("default"); err != nil {
		t.Fatal(err)
	}
	_, err := store.Get("default")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing credential, got %v", err)
	}
}

func TestMissingArgumentUsesUsageExitCode(t *testing.T) {
	state, out, _ := testState(t, "https://api.nexrender.com/api/v2", strings.NewReader(""))
	code := Execute(context.Background(), state, []string{"--json", "job", "show"})
	if code != 2 {
		t.Fatalf("exit = %d, want 2; output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), `"code": "usage_error"`) {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestSetupShowsWhereToCreateAPIToken(t *testing.T) {
	// A server without sign-in through the browser, as an on-prem install is
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	state.Credential = &memoryCredentials{}

	if code := Execute(context.Background(), state, []string{"setup", "--skip-agents"}); code == 0 {
		t.Fatalf("expected non-interactive setup to require token input: %s", out.String())
	}
	if !strings.Contains(stderr.String(), apiTokenSettingsURL) {
		t.Fatalf("setup did not show API token URL: %s", stderr.String())
	}
}

func TestTeamShowReportsTheTokensTeam(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/team" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"01JTEAM","name":"Vanguard","trial":{"jobsLeft":87,"expiresAt":"2026-11-17T10:00:00Z"}}`)
	}))
	defer server.Close()
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"--json", "team", "show"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	var envelope struct {
		Data    api.Team `json:"data"`
		Summary string   `json:"summary"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out.String())
	}
	if envelope.Data.Id != "01JTEAM" || envelope.Data.Name != "Vanguard" || envelope.Data.Trial == nil || envelope.Data.Trial.JobsLeft != 87 {
		t.Fatalf("unexpected team: %+v", envelope.Data)
	}
	if envelope.Summary != "Team Vanguard" {
		t.Fatalf("summary = %q", envelope.Summary)
	}
}

func TestTeamShowReportsATeamWithoutTrial(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"01JTEAM","name":"Vanguard","trial":null}`)
	}))
	defer server.Close()
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"team", "show"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	if !strings.Contains(out.String(), `"trial": null`) || !strings.Contains(out.String(), `"name": "Vanguard"`) {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestSkillUpdateRefreshesOnlyCLIInstalledSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	agentsPath := filepath.Join(home, ".agents", "skills", "nexrender")
	state, out, _ := testState(t, "https://api.nexrender.com/api/v2", strings.NewReader(""))
	if code := Execute(context.Background(), state, []string{"--json", "skill", "install", "--agent", "agents"}); code != 0 {
		t.Fatalf("install exit = %d: %s", code, out.String())
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude", "skills", "nexrender"), 0o755); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := Execute(context.Background(), state, []string{"--json", "skill", "update"}); code != 0 {
		t.Fatalf("update exit = %d: %s", code, out.String())
	}
	var envelope struct {
		Data []SkillInstallResult `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(envelope.Data) != 1 || envelope.Data[0].Agent != "agents" || envelope.Data[0].Path != agentsPath {
		t.Fatalf("updated = %+v", envelope.Data)
	}
}

func TestSetupAsksForANewTokenWhenTheSavedOneIsRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new-token" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":"invalid token"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[]`)
	}))
	defer server.Close()
	state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader("new-token\n"))
	credentials := &memoryCredentials{token: "old-token"}
	state.Credential = credentials

	if code := Execute(context.Background(), state, []string{"setup", "--skip-agents", "--token-stdin"}); code != 0 {
		t.Fatalf("exit = %d, output = %s %s", code, out.String(), stderr.String())
	}
	if credentials.token != "new-token" {
		t.Fatalf("stored token = %q", credentials.token)
	}
	if !strings.Contains(stderr.String(), "saved credential was rejected") {
		t.Fatalf("setup did not explain the prompt: %s", stderr.String())
	}
}

func TestSetupDoesNotReplaceARejectedEnvironmentToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader("new-token\n"))
	state.Credential = &environmentCredentials{token: "env-token"}

	if code := Execute(context.Background(), state, []string{"--json", "setup", "--skip-agents", "--token-stdin"}); code == 0 {
		t.Fatalf("expected a rejected NEXRENDER_API_KEY to fail: %s", out.String())
	}
	if !strings.Contains(out.String(), "authentication_failed") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

type environmentCredentials struct {
	memoryCredentials
	token string
}

func (e *environmentCredentials) Get(string) (auth.Credential, error) {
	return auth.Credential{Token: e.token, Source: "environment"}, nil
}

func signedInState(t *testing.T, server *oauthtest.Server) (*State, *memoryCredentials, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader(""))
	credentials := &memoryCredentials{}
	state.Credential = credentials
	state.OpenBrowser = server.ApproveInBrowser
	if code := Execute(context.Background(), state, []string{"auth", "login"}); code != 0 {
		t.Fatalf("login exit = %d: %s %s", code, out.String(), stderr.String())
	}
	out.Reset()
	return state, credentials, out, stderr
}

func TestLoginSignsInThroughTheBrowserAndCallsTheAPIWithTheAccessToken(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	server.PendingPolls = 1 << 30
	state, credentials, out, stderr := signedInState(t, server)

	if !strings.Contains(stderr.String(), server.URL+"/oauth/authorize") || !strings.Contains(stderr.String(), "ABCD-EFGH") {
		t.Fatalf("login did not show the link and the code: %s", stderr.String())
	}
	access, refresh := server.Latest()
	stored := auth.Parse(credentials.token, "test")
	if stored.Session == nil || stored.Token != access || stored.Session.RefreshToken != refresh {
		t.Fatalf("stored credential = %q", credentials.token)
	}
	// The stand-in API takes only the access token it issued
	if code := Execute(context.Background(), state, []string{"--json", "job", "list"}); code != 0 {
		t.Fatalf("job list exit = %d: %s", code, out.String())
	}
}

func TestAnExpiredSignInIsRenewedBeforeACall(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	server.PendingPolls = 1 << 30
	state, credentials, out, _ := signedInState(t, server)

	session := *auth.Parse(credentials.token, "test").Session
	session.ExpiresAt = time.Now().Add(-time.Minute)
	credentials.token = session.Encode()

	if code := Execute(context.Background(), state, []string{"--json", "job", "list"}); code != 0 {
		t.Fatalf("job list exit = %d: %s", code, out.String())
	}
	access, refresh := server.Latest()
	stored := auth.Parse(credentials.token, "test")
	if access == session.AccessToken || stored.Token != access || stored.Session.RefreshToken != refresh {
		t.Fatalf("the renewed tokens were not stored: %q", credentials.token)
	}
}

func TestASignInThatIsOverAsksToSignInAgain(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	server.PendingPolls = 1 << 30
	state, credentials, out, _ := signedInState(t, server)

	session := *auth.Parse(credentials.token, "test").Session
	session.ExpiresAt = time.Now().Add(-time.Minute)
	credentials.token = session.Encode()
	server.Dead = true

	if code := Execute(context.Background(), state, []string{"--json", "job", "list"}); code != clierr.ExitAuth {
		t.Fatalf("exit = %d, want %d: %s", code, clierr.ExitAuth, out.String())
	}
	if !strings.Contains(out.String(), `"code": "authentication_required"`) {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestLogoutEndsTheSignInAtTheServer(t *testing.T) {
	server := oauthtest.New()
	defer server.Close()
	server.PendingPolls = 1 << 30
	state, credentials, out, _ := signedInState(t, server)
	access, _ := server.Latest()

	if code := Execute(context.Background(), state, []string{"auth", "logout"}); code != 0 {
		t.Fatalf("logout exit = %d: %s", code, out.String())
	}
	if len(server.Revoked) != 1 || server.Revoked[0] != access || credentials.token != "" {
		t.Fatalf("revoked = %v, stored = %q", server.Revoked, credentials.token)
	}
}

func TestLoginWithATokenStillStoresAnAPIToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer api-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `[]`)
	}))
	defer server.Close()
	state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader("api-token\n"))
	credentials := &memoryCredentials{}
	state.Credential = credentials

	if code := Execute(context.Background(), state, []string{"auth", "login", "--token-stdin"}); code != 0 {
		t.Fatalf("exit = %d: %s %s", code, out.String(), stderr.String())
	}
	if credentials.token != "api-token" {
		t.Fatalf("stored = %q", credentials.token)
	}
}

func TestJobJoinPrintsAStatusForEveryChild(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"id":"job-1","status":"pending","outputUrl":"https://example.test/out.mp4","children":[{"id":"child-1","children":[{"id":"child-2","status":"queued"}]}]}`)
	}))
	defer server.Close()
	state, out, _ := testState(t, server.URL+"/api/v2", strings.NewReader(`{"assets":[{"type":"video","src":"https://example.test/a.mp4"}]}`))
	if code := Execute(context.Background(), state, []string{"--json", "job", "join", "--file", "-"}); code != 0 {
		t.Fatalf("exit = %d, output = %s", code, out.String())
	}
	var envelope struct {
		Data struct {
			ID       string `json:"id"`
			Children []struct {
				ID       string  `json:"id"`
				Status   *string `json:"status"`
				Children []struct {
					Status *string `json:"status"`
				} `json:"children"`
			} `json:"children"`
		}
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	children := envelope.Data.Children
	if envelope.Data.ID != "job-1" || len(children) != 1 || children[0].ID != "child-1" {
		t.Fatalf("output = %s", out.String())
	}
	if children[0].Status == nil || *children[0].Status != "" {
		t.Fatalf("a child without a status lost its status key: %s", out.String())
	}
	if len(children[0].Children) != 1 || children[0].Children[0].Status == nil || *children[0].Children[0].Status != "queued" {
		t.Fatalf("nested child = %s", out.String())
	}
}

func TestFontUploadPreservesNameAndType(t *testing.T) {
	for name, contentType := range map[string]string{"Brand.ttf": "font/ttf", "Médium.OTF": "font/otf"} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				file, header, err := r.FormFile("font")
				if err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				defer file.Close()
				data, err := io.ReadAll(file)
				if err != nil || string(data) != "bytes" || header.Filename != name || header.Header.Get("Content-Type") != contentType || r.URL.Path != "/api/v2/fonts" {
					t.Errorf("wrong font upload %v, %v", header, err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(map[string]string{"fileName": name, "format": contentType[5:]})
			}))
			defer server.Close()
			file := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(file, []byte("bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			state, out, stderr := testState(t, server.URL+"/api/v2", strings.NewReader(""))
			if code := Execute(context.Background(), state, []string{"--json", "font", "upload", file}); code != 0 || !strings.Contains(out.String(), name) || !strings.Contains(out.String(), `"format"`) {
				t.Fatalf("exit %d %s %s", code, out, stderr)
			}
		})
	}
}

func TestFontUploadRejectsCollectionsAndWebFonts(t *testing.T) {
	for _, name := range []string{"collection.ttc", "web.woff", "web.woff2"} {
		state, _, _ := testState(t, "http://127.0.0.1/api/v2", strings.NewReader(""))
		if err := newFontUploadCommand(state).RunE(nil, []string{name}); err == nil || !strings.Contains(err.Error(), ".otf") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
