package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, srvURL string, args ...string) (string, error) {
	t.Helper()
	t.Setenv("ZAPX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	t.Setenv("ZAPX_TOKEN", "zapx_test")
	t.Setenv("ZAPX_CONTEXT", "")
	t.Setenv("ZAPX_ENDPOINT", srvURL)
	var out, errOut bytes.Buffer
	a := &app{out: &out, errOut: &errOut, in: strings.NewReader("")}
	root := a.rootCmd()
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	return out.String(), err
}

func fakeAPI(t *testing.T, calls *[]string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls = append(*calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/vservers":
			_, _ = w.Write([]byte(`{"success":true,"data":{"vservers":[{"id":"cmxvs00000000000000000001","numericId":7,"name":"web","status":"running","primaryIp":"203.0.113.5"}]}}`))
		case "/api/v1/orders":
			if r.Method == "POST" {
				b, _ := io.ReadAll(r.Body)
				if !strings.Contains(string(b), `"requestImmediateStart":true`) {
					w.WriteHeader(400)
					_, _ = w.Write([]byte(`{"success":false,"error":"x","code":"WITHDRAWAL_EARLY_START_REQUIRED"}`))
					return
				}
				_, _ = w.Write([]byte(`{"success":true,"data":{"order":{"orderId":"cmxorder2","status":"paid"}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"orders":[{"id":"cmxorder1","orderNumber":12,"status":"completed","totalCents":579,"currency":"eur","billingCycleSlug":"monthly","items":[{"id":"i","resourceType":"vserver","resourceId":"cmxvs1"}]}],"nextCursor":null}}`))
		case "/api/v1/vservers/cmxvs00000000000000000001/reinstall":
			b, _ := io.ReadAll(r.Body)
			*calls = append(*calls, string(b))
			_, _ = w.Write([]byte(`{"success":true,"data":{"operation":{"id":"op1","status":"running"}}}`))
		case "/api/v1/orders/preview":
			_, _ = w.Write([]byte(`{"success":true,"data":{"preview":{"allowed":true,"blockingReasons":[],"currency":"eur","totalCents":579,"lines":[]}}}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"success":false,"error":"not found","code":"not_found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestVServerListJSON(t *testing.T) {
	var calls []string
	srv := fakeAPI(t, &calls)
	out, err := run(t, srv.URL, "vserver", "list", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 1 || list[0]["name"] != "web" {
		t.Fatalf("output %q (%v)", out, err)
	}
}

func TestResolveByName(t *testing.T) {
	var calls []string
	srv := fakeAPI(t, &calls)
	_, err := run(t, srv.URL, "vserver", "cancel", "web")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected confirmation error, got %v", err)
	}
	for _, c := range calls {
		if strings.Contains(c, "billing/cancel") {
			t.Fatal("cancel was sent without confirmation")
		}
	}
}

func TestOrderNeedsConfirmation(t *testing.T) {
	var calls []string
	srv := fakeAPI(t, &calls)
	_, err := run(t, srv.URL, "vserver", "order", "--plan", "vps-4gb", "--region", "de-egh", "--template", "tpl")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected confirmation error, got %v", err)
	}
	for _, c := range calls {
		if c == "POST /api/v1/orders" {
			t.Fatal("order was placed without confirmation")
		}
	}
	if len(calls) == 0 || calls[0] != "POST /api/v1/orders/preview" {
		t.Fatalf("preview must come first: %v", calls)
	}
}

func TestReinstallFirewallChoice(t *testing.T) {
	for flag, want := range map[string]string{"": `"keepFirewall":true`, "--reset-firewall": `"keepFirewall":false`} {
		var calls []string
		srv := fakeAPI(t, &calls)
		args := []string{"vserver", "reinstall", "web", "--yes", "--no-wait"}
		if flag != "" {
			args = append(args, flag)
		}
		if _, err := run(t, srv.URL, args...); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(calls, " "), want) {
			t.Fatalf("flag %q: expected %s in %v", flag, want, calls)
		}
	}
}

func TestOrders(t *testing.T) {
	var calls []string
	srv := fakeAPI(t, &calls)
	out, err := run(t, srv.URL, "orders")
	if err != nil || !strings.Contains(out, "cmxorder1") || !strings.Contains(out, "vserver cmxvs1") {
		t.Fatalf("output %q (%v)", out, err)
	}
}

func TestImmediateStartNeedsItsOwnFlag(t *testing.T) {
	var calls []string
	srv := fakeAPI(t, &calls)
	args := []string{"vserver", "order", "--plan", "vps-4gb", "--region", "de-egh", "--template", "tpl", "--yes", "--no-wait"}
	if _, err := run(t, srv.URL, args...); err == nil || !strings.Contains(err.Error(), "--request-immediate-start") {
		t.Fatalf("--yes alone must not declare the immediate start: %v", err)
	}
	if out, err := run(t, srv.URL, append(args, "--request-immediate-start")...); err != nil || !strings.Contains(out, "cmxorder2") {
		t.Fatalf("output %q (%v)", out, err)
	}
}

func TestNotLoggedIn(t *testing.T) {
	t.Setenv("ZAPX_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	t.Setenv("ZAPX_TOKEN", "")
	t.Setenv("ZAPX_CONTEXT", "")
	var out, errOut bytes.Buffer
	a := &app{out: &out, errOut: &errOut, in: strings.NewReader("")}
	root := a.rootCmd()
	root.SetArgs([]string{"me"})
	if err := root.ExecuteContext(context.Background()); err == nil || !strings.Contains(err.Error(), "zapx login") {
		t.Fatalf("unexpected %v", err)
	}
}

func TestSSHKeyAssignWaitsUntilInstalled(t *testing.T) {
	const vs = "cmxvs00000000000000000001"
	newAPI := func(status string, states ...string) (*httptest.Server, *int) {
		polls := new(int)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.URL.Path == "/api/v1/vservers/"+vs:
				_, _ = w.Write([]byte(`{"success":true,"data":{"vserver":{"id":"` + vs + `","status":"` + status + `"}}}`))
			case r.Method == "POST":
				w.WriteHeader(201)
				_, _ = w.Write([]byte(`{"success":true,"data":{"assignment":{"sshKeyId":"k1","deployState":"pending"}}}`))
			default:
				st := states[min(*polls, len(states)-1)]
				*polls++
				kind := "null"
				if st == "failed" {
					kind = `"guest_unreachable"`
				}
				_, _ = w.Write([]byte(`{"success":true,"data":{"sshKeys":[{"assignmentId":"a","sshKeyId":"k1","name":"laptop","deployState":"` + st + `","deployErrorKind":` + kind + `}]}}`))
			}
		}))
		t.Cleanup(srv.Close)
		return srv, polls
	}
	assign := []string{"vserver", "ssh-key", "assign", vs, "k1", "--poll-interval", "1ms"}

	srv, polls := newAPI("running", "pending", "pending", "applied")
	out, err := run(t, srv.URL, assign...)
	if err != nil || !strings.Contains(out, "installed") || *polls != 3 {
		t.Fatalf("applied: %v %q polls=%d", err, out, *polls)
	}
	srv, _ = newAPI("running", "pending", "failed")
	if _, err = run(t, srv.URL, assign...); err == nil || !strings.Contains(err.Error(), "ssh-key assign") {
		t.Fatalf("failed: %v", err)
	}
	srv, _ = newAPI("stopped", "pending")
	if out, err = run(t, srv.URL, assign...); err != nil || !strings.Contains(out, "pending") {
		t.Fatalf("stopped: %v %q", err, out)
	}
	srv, polls = newAPI("running", "pending")
	if _, err = run(t, srv.URL, append(assign, "--no-wait")...); err != nil || *polls != 0 {
		t.Fatalf("no-wait: %v polls=%d", err, *polls)
	}
	srv, _ = newAPI("running", "failed")
	if out, err = run(t, srv.URL, "vserver", "ssh-key", "list", vs); err != nil || !strings.Contains(out, "failed (guest_unreachable)") {
		t.Fatalf("list: %v %q", err, out)
	}
	if _, err = run(t, srv.URL, "vserver", "order", "--plan", "p", "--region", "r", "--template", "t", "--no-wait", "--ssh-key", "k1"); err == nil || !strings.Contains(err.Error(), "--no-wait") {
		t.Fatalf("order --no-wait --ssh-key: %v", err)
	}
}
