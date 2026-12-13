package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackvaughanjr/2snipe-manager/internal/scheduler"
	"github.com/jackvaughanjr/2snipe-manager/internal/state"
	"github.com/spf13/cobra"
)

// Re-execute the CLI with isolated flags, config and state, including os.Exit.
func TestCLIProcess(t *testing.T) {
	if os.Getenv("SNIPEMGR_TEST_CLI") != "1" {
		return
	}
	http.DefaultTransport = fixtureRegistry{}
	os.Args = append(os.Args[:1], os.Args[3:]...)
	Execute()
	os.Exit(0)
}

type fixtureRegistry struct{}

func (fixtureRegistry) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	status := http.StatusOK
	var body string
	switch {
	case path == "/search/repositories":
		body = `{"items":[{"name":"beta"},{"name":"alpha"}]}`
		if strings.Contains(req.URL.Query().Get("q"), "user:empty") {
			body = `{"items":[]}`
		}
	case strings.HasSuffix(path, "/contents/2snipe.json"):
		name := strings.Split(path, "/")[3]
		manifest := fmt.Sprintf(`{"name":%q,"display_name":"Display","version":"2.0.0",
			"description":"Full description","category":"Licenses",
			"config_schema":[{"key":"app.token","label":"Token","required":true,"secret":true}],
			"releases":{"github_releases":true,"asset_pattern":"{os}-{arch}"}}`, name)
		body = fmt.Sprintf(`{"encoding":"base64","content":%q}`, base64.StdEncoding.EncodeToString([]byte(manifest)))
	case strings.HasSuffix(path, "/releases/latest"):
		asset := runtime.GOOS + "-" + runtime.GOARCH
		if runtime.GOOS == "windows" {
			asset += ".exe"
		}
		body = fmt.Sprintf(`{"tag_name":"v2.0.1","assets":[{"name":%q,"browser_download_url":"https://example.test/%s"}]}`,
			asset, strings.Split(path, "/")[3])
	case path == "/beta":
		status = http.StatusBadGateway
	case path == "/alpha":
		body = "fixture binary"
	default:
		return nil, fmt.Errorf("unexpected request to %s", path)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func cliDir(t *testing.T, owner, installed string) string {
	t.Helper()
	dir := t.TempDir()
	config := "state:\n  path: state.json\nregistry:\n  sources:\n    - owner: " + owner + "\n"
	if err := os.WriteFile(filepath.Join(dir, "snipemgr.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(installed), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runCLI(t *testing.T, dir string, wantExit int, args ...string) (string, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"SNIPEMGR_TEST_CLI=1", "HOME=" + dir, "USERPROFILE=" + dir}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantExit {
		t.Fatalf("%v: %v, want exit %d, stdout %q, stderr %q", args, err, wantExit, out.String(), stderr.String())
	}
	return out.String(), stderr.String()
}

func checkJSON(t *testing.T, out, want string) {
	t.Helper()
	var gotValue, wantValue any
	// Unmarshal rejects trailing non-whitespace, including a second JSON value.
	if err := json.Unmarshal([]byte(out), &gotValue); err != nil || !strings.HasSuffix(out, "\n") {
		t.Fatalf("expected one newline-terminated document, got %q (%v)", out, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("got %s, want %s", out, want)
	}
}

const installedPair = `{"integrations":{
	"beta":{"version":"1.0.0","schedule":"manual"},
	"alpha":{"version":"1.1.0","enabled":true,"schedule":"0 6 * * *",
		"last_run_at":"2026-01-02T01:02:03+02:00","last_run_result":"failed"}
}}`

func TestJSONCommands(t *testing.T) {
	const status = `[
		{"name":"alpha","version":"1.1.0","enabled":true,"schedule":"0 6 * * *","last_run_at":"2026-01-01T23:02:03Z","last_run_result":"failed"},
		{"name":"beta","version":"1.0.0","enabled":false,"schedule":"manual","last_run_at":null,"last_run_result":null}]`
	for _, tc := range []struct {
		args, owner, installed, want, stderr string
	}{
		{"list --json", "empty", "{}", "[]", "Warning:"},
		{"status --json", "example", "{}", "[]", ""},
		{"upgrade --json", "example", "{}", "[]", "Warning:"},
		{"upgrade --json --all", "example", `{"integrations":{"alpha":{"version":"2.0.0"}}}`, "[]", "Warning:"},
		{"status --json --verbose", "example", installedPair, status, ""},
		{"status --debug --json --log-format json", "example", installedPair, status, ""},
		{"list --json --debug --log-format json", "example", `{"integrations":{"alpha":{"version":"1.0.0"}}}`, `[
			{"name":"beta","version":"2.0.0","category":"Licenses","description":"Full description","installed":false,"installed_version":"","update_available":false},
			{"name":"alpha","version":"2.0.0","category":"Licenses","description":"Full description","installed":true,"installed_version":"1.0.0","update_available":true}]`, `"level":"DEBUG"`},
		{"install alpha --json --field app.token=private --verbose", "example", "{}",
			`{"name":"alpha","version":"2.0.0","cloud_run_job":null,"scheduler_job":null}`, "INFO"},
		{"upgrade --json", "example", installedPair, `[
			{"name":"beta","before_version":"1.0.0","target_version":"2.0.0","after_version":"1.0.0","result":"available","error":null},
			{"name":"alpha","before_version":"1.1.0","target_version":"2.0.0","after_version":"1.1.0","result":"available","error":null}]`, "Warning:"},
		{"upgrade --all --json", "example", installedPair, `[
			{"name":"beta","before_version":"1.0.0","target_version":"2.0.0","after_version":"1.0.0","result":"failed","error":"downloading binary: download returned HTTP 502"},
			{"name":"alpha","before_version":"1.1.0","target_version":"2.0.0","after_version":"2.0.1","result":"upgraded","error":null}]`, "snipemgr config alpha"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			dir := cliDir(t, tc.owner, tc.installed)
			out, stderr := runCLI(t, dir, 0, strings.Fields(tc.args)...)
			checkJSON(t, out, tc.want)
			if !strings.Contains(stderr, tc.stderr) || strings.Contains(stderr, "private") {
				t.Errorf("unexpected stderr %q", stderr)
			}
		})
	}
}

func TestJSONErrors(t *testing.T) {
	for _, tc := range []struct{ args, message string }{
		{"run --json", "accepts 1 arg"},
		{"install --json", "integration name required"},
		{"run absent --json", "is not installed"},
		{"install alpha --json --field private", "expected key=value"},
		{"status --json --invalid", "unknown flag"},
		{"list --invalid --json", "unknown flag"},
		{"upgrade --json --all=invalid", "invalid argument"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			out, stderr := runCLI(t, cliDir(t, "example", "{}"), 1, strings.Fields(tc.args)...)
			var doc map[string]string
			if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc) != 1 ||
				!strings.Contains(doc["error"], tc.message) || !strings.HasSuffix(out, "\n") ||
				strings.Contains(out, "private") || stderr != "" {
				t.Fatalf("expected only an error containing %q, got stdout %q stderr %q", tc.message, out, stderr)
			}
		})
	}
}

func TestPlainStatus(t *testing.T) {
	dir := cliDir(t, "empty", "{}")
	out, _ := runCLI(t, dir, 0, "status")
	if out != "No integrations installed. Run 'snipemgr list' to see available integrations.\n" {
		t.Errorf("empty status: %q", out)
	}
	out, _ = runCLI(t, cliDir(t, "empty", installedPair), 0, "status", "--log-format", "json")
	for _, line := range []string{
		"INTEGRATION ENABLED VERSION SCHEDULE LAST RUN RESULT",
		"alpha ✓ enabled v1.1.0 0 6 * * * 2026-01-01 23:02 UTC failed",
		"beta ✗ paused v1.0.0 manual never —",
	} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), line) {
			t.Errorf("missing %q in %q", line, out)
		}
	}
}

func TestTriggerResult(t *testing.T) {
	for _, tc := range []struct{ resource, want string }{
		{"projects/p/locations/r/jobs/job/executions/job-1",
			`{"status":"started","execution_id":"job-1","operation":null}`},
		{"projects/p/locations/r/operations/op-1",
			`{"status":"started","execution_id":null,"operation":"projects/p/locations/r/operations/op-1"}`},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			if err := writeJSON(cmd, triggerResult(tc.resource)); err != nil {
				t.Fatal(err)
			}
			checkJSON(t, out.String(), tc.want)
		})
	}
}

type fakeScheduler struct {
	scheduler.Scheduler
	execution *scheduler.Execution
	err       error
}

func (f fakeScheduler) GetLastExecution(context.Context, string, string, string) (*scheduler.Execution, error) {
	return f.execution, f.err
}

func TestLastRun(t *testing.T) {
	entry := state.InstalledIntegration{
		SecretsBackend: "gcp", CloudRunJob: "job", LastRunAt: "2026-01-01T00:00:00Z", LastRunResult: "failed",
	}
	s := &state.State{Integrations: map[string]state.InstalledIntegration{"job": entry}}
	completed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("offset", 3600))
	for _, tc := range []struct {
		name                                 string
		sched                                fakeScheduler
		at, result, displayAt, displayResult string
	}{
		{"completed", fakeScheduler{execution: &scheduler.Execution{Status: "success", CompletedAt: completed}},
			"2026-01-02T02:04:05Z", "success", "2026-01-02 02:04 UTC", "✓ success"},
		{"running", fakeScheduler{execution: &scheduler.Execution{Status: "running"}},
			entry.LastRunAt, "running", "2026-01-01 00:00 UTC", "⟳ running"},
		{"lookup failed", fakeScheduler{err: errors.New("offline")},
			entry.LastRunAt, "failed", "2026-01-01 00:00 UTC", "failed"},
		{"no execution", fakeScheduler{},
			entry.LastRunAt, "failed", "2026-01-01 00:00 UTC", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := statusRows(s, tc.sched, "p", "r")[0]
			if row.LastRunAt == nil || *row.LastRunAt != tc.at || row.LastRunResult == nil || *row.LastRunResult != tc.result {
				t.Errorf("expected %s %s, got %+v", tc.at, tc.result, row)
			}
			at, result := lastRunDisplay("job", entry, tc.sched, "p", "r")
			if at != tc.displayAt || result != tc.displayResult {
				t.Errorf("unexpected display %q %q", at, result)
			}
		})
	}
}
