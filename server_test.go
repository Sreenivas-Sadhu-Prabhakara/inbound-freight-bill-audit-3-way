package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sreenivas-sadhu-prabhakara/inbound-freight-bill-audit-3-way/internal/freight"
)

func newTestServer(t *testing.T, path string) *Server {
	t.Helper()
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>t</title>")}}
	s := NewServer(store, ui)
	s.today = func() string { return "2026-12-29" }
	return s
}

func do(t *testing.T, srv *Server, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(method, target, reader))
	return rec
}

func ok(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
}

// seed keys the docs page's worked example through the API, as the interface does.
func seed(t *testing.T, srv *Server) int {
	t.Helper()
	ok(t, do(t, srv, "PUT", "/api/transporter", map[string]string{"name": "Sri Balaji Roadways", "option": "rcm"}))
	for _, r := range []map[string]any{
		{"transporter": "Sri Balaji Roadways", "origin": "Bhiwandi", "destination": "Pune", "basis": "per_tonne", "rate": "1,850", "minChargeKg": "9,000", "validFrom": "2026-10-01"},
		{"transporter": "Sri Balaji Roadways", "origin": "Bhiwandi", "destination": "Nashik", "basis": "per_trip", "rate": "14,500", "validFrom": "2026-10-01"},
		{"transporter": "Sri Balaji Roadways", "origin": "Bhiwandi", "destination": "Surat", "basis": "per_km", "rate": "52", "distanceKm": "280", "validFrom": "2026-10-01"},
	} {
		ok(t, do(t, srv, "PUT", "/api/rate", r))
	}
	ok(t, do(t, srv, "POST", "/api/lrs", map[string]string{"transporter": "Sri Balaji Roadways", "rows": "4101\t2026-11-03\tBhiwandi\tPune\t9540\t6,20,000\t381234567890\t2026-11-05\n" +
		"4102\t2026-11-04\tBhiwandi\tPune\t7200\t\t38123456789012\t2026-11-06\n" +
		"4103\t2026-11-07\tBhiwandi\tNashik\t8000\t\t381234567891\t\n" +
		"4104\t2026-11-10\tBhiwandi\tSurat\t5000\t\t381234567892\t2026-11-12\n"}))
	rec := do(t, srv, "PUT", "/api/bill", map[string]string{"transporter": "Sri Balaji Roadways", "billNo": "SBR/1123", "billDate": "2026-11-30", "taxable": "83,049.00", "gstRate": "0", "gstAmount": "0",
		"lines": "4101,Bhiwandi,Pune,9800,,1850,18130\n4102,Bhiwandi,Pune,9000,,1850,16650\n4103,Bhiwandi,Nashik,,,,14500\n4104,Bhiwandi,Surat,,310,52,16120\n4101,Bhiwandi,Pune,9540,,1850,17649"})
	ok(t, rec)
	var out struct{ ID int }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.ID
}

func TestAuditAndStatementThroughTheAPIAndAfterARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	srv := newTestServer(t, path)
	id := seed(t, srv)

	// A restart reads the same file and gives the same statement.
	srv = newTestServer(t, path)
	rec := do(t, srv, "GET", "/api/audit?bill="+itoa(id), nil)
	ok(t, rec)
	var a freight.BillAudit
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.ApprovedPaise != 48859_00 || a.DisputedPaise != 34190_00 || a.RCMPaise != 2442_95 || !a.Draft {
		t.Errorf("after restart: approved %d disputed %d rcm %d draft %v", a.ApprovedPaise, a.DisputedPaise, a.RCMPaise, a.Draft)
	}
	rec = do(t, srv, "GET", "/api/statement.csv?bill="+itoa(id), nil)
	ok(t, rec)
	if cd := rec.Header().Get("Content-Disposition"); strings.Contains(cd, "Balaji") || strings.Contains(cd, "SBR") {
		t.Errorf("the export filename carries the transporter or bill: %s", cd)
	}
	if !strings.Contains(rec.Body.String(), "DRAFT") || !strings.Contains(rec.Body.String(), "Rs 48,859.00") {
		t.Errorf("statement: %s", rec.Body)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("data file permissions: %v %v", fi, err)
	}
}

func TestContractChangeThatRewritesApprovalsNeedsConfirmation(t *testing.T) {
	srv := newTestServer(t, filepath.Join(t.TempDir(), "data.json"))
	id := seed(t, srv)
	change := map[string]any{"id": 1, "transporter": "Sri Balaji Roadways", "origin": "Bhiwandi", "destination": "Pune", "basis": "per_tonne", "rate": "1,900", "minChargeKg": "9000", "validFrom": "2026-10-01"}
	rec := do(t, srv, "PUT", "/api/rate", change)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "SBR/1123 line 1") {
		t.Fatalf("unconfirmed rate change: %d %s", rec.Code, rec.Body)
	}
	// Refused means unchanged.
	var a freight.BillAudit
	_ = json.Unmarshal(do(t, srv, "GET", "/api/audit?bill="+itoa(id), nil).Body.Bytes(), &a)
	if a.Lines[0].ApprovedPaise != 17649_00 {
		t.Errorf("a refused change still changed line 1 to %d", a.Lines[0].ApprovedPaise)
	}
	change["confirm"] = true
	ok(t, do(t, srv, "PUT", "/api/rate", change))
	_ = json.Unmarshal(do(t, srv, "GET", "/api/audit?bill="+itoa(id), nil).Body.Bytes(), &a)
	if a.Lines[0].ApprovedPaise != 18126_00 { // 9.54 t x 1,900
		t.Errorf("confirmed change: line 1 approved %d", a.Lines[0].ApprovedPaise)
	}
	// A settings change that moves money is checked the same way.
	rec = do(t, srv, "PUT", "/api/settings", map[string]any{"lineTolerance": "10", "weightToleranceKg": "300", "gstTolerance": "1", "ewayLimit": "50,000", "confirmed": true})
	if rec.Code != http.StatusConflict {
		t.Errorf("a weight tolerance that changes line 1 was saved unconfirmed: %d %s", rec.Code, rec.Body)
	}
}

func TestBadInputIsRefusedWithEveryProblemNamed(t *testing.T) {
	srv := newTestServer(t, filepath.Join(t.TempDir(), "data.json"))
	seed(t, srv)
	rec := do(t, srv, "POST", "/api/lrs", map[string]string{"transporter": "Sri Balaji Roadways", "rows": "5001,2026-11-03,A,B,9.5\n5002,2027-03-01,A,B,10\n5003,2026-11-03,A,B,10"})
	var out struct {
		Error    string
		Problems []string
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusBadRequest || len(out.Problems) != 2 {
		t.Fatalf("bad LR rows: %d %s", rec.Code, rec.Body)
	}
	var st stateResponse
	_ = json.Unmarshal(do(t, srv, "GET", "/api/state", nil).Body.Bytes(), &st)
	if len(st.LRs) != 4 {
		t.Errorf("a refused block still saved some rows: %d LRs", len(st.LRs))
	}
	if rec := do(t, srv, "PUT", "/api/settings", map[string]any{"lineTolerance": "1,5", "ewayLimit": "50000"}); rec.Code != http.StatusBadRequest {
		t.Errorf("a tolerance of 1,5 was accepted: %s", rec.Body)
	}
	if rec := do(t, srv, "PUT", "/api/transporter", map[string]string{"name": "X", "option": "gst12"}); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown GST option was accepted: %s", rec.Body)
	}
	if rec := do(t, srv, "PUT", "/api/bill", map[string]any{"transporter": "Sri Balaji Roadways", "billNo": "Z", "billDate": "2026-12-01", "lines": "1,A,B,,,,1", "extra": 1}); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown field was accepted: %s", rec.Body)
	}
}

func TestDamagedDataFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"empty.json": "", "cut.json": `{"bills": [`, "rubbish.json": "not json"} {
		path := filepath.Join(dir, name)
		_ = os.WriteFile(path, []byte(content), 0o600)
		if _, err := OpenStore(path); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%s opened (err %v)", name, err)
		}
	}
}

func TestFailedWriteChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := OpenStore(filepath.Join(dir, "register.json"))
	if err != nil {
		t.Fatal(err)
	}
	count := func() (n int) { s.Read(func(r *freight.Register) { n = len(r.Transporters) }); return }
	add := func(name string, fail error) error {
		return s.Write(func(r *freight.Register) error {
			_, _ = r.PutTransporter(freight.TransporterInput{Name: name, Option: "rcm"})
			return fail
		})
	}
	if err := add("Good", nil); err != nil {
		t.Fatal(err)
	}
	if err := add("Rejected", errors.New("no")); err == nil || count() != 1 {
		t.Fatalf("a rejected edit stayed in memory (%d)", count())
	}
	_ = os.RemoveAll(dir)
	_ = os.WriteFile(dir, nil, 0o600) // the folder is now a file, so every save fails
	if err := add("Unsaved", nil); err == nil || count() != 1 {
		t.Fatalf("a failed save stayed in memory (%d)", count())
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// Review: an older bill keyed after a newer one that repeats its LR moved the
// approval onto itself and silently held the bill already approved (and likely
// paid), so the LR was approved twice over time. Saving or removing a bill that
// changes another bill's approval now waits for confirmation, as a rate does.
func TestABillThatRewritesAnotherBillsApprovalNeedsConfirmation(t *testing.T) {
	srv := newTestServer(t, filepath.Join(t.TempDir(), "data.json"))
	seed(t, srv) // SBR/1123 dated 2026-11-30 approves LR 4104 on line 4
	older := map[string]any{"transporter": "Sri Balaji Roadways", "billNo": "SBR/1101", "billDate": "2026-11-15", "taxable": "14,560", "gstRate": "0", "gstAmount": "0",
		"lines": "4104,Bhiwandi,Surat,,280,52,14560"}
	rec := do(t, srv, "PUT", "/api/bill", older)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "SBR/1123 line 4") {
		t.Fatalf("an older bill repeating an approved LR was saved unconfirmed: %d %s", rec.Code, rec.Body)
	}
	var st stateResponse
	_ = json.Unmarshal(do(t, srv, "GET", "/api/state", nil).Body.Bytes(), &st)
	if len(st.Bills) != 1 {
		t.Fatalf("a refused bill was saved: %d bills", len(st.Bills))
	}
	older["confirm"] = true
	rec = do(t, srv, "PUT", "/api/bill", older)
	ok(t, rec)
	var saved struct{ ID int }
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	// Editing a bill does not ask about its own lines.
	older["id"], older["confirm"] = saved.ID, false
	older["lines"] = "4104,Bhiwandi,Surat,,280,52,14560.00"
	ok(t, do(t, srv, "PUT", "/api/bill", older))
	// Removing it would release the line held on SBR/1123 again: that is asked too.
	if rec := do(t, srv, "DELETE", "/api/bill?id="+itoa(saved.ID), nil); rec.Code != http.StatusConflict {
		t.Fatalf("removing a bill that re-approves another bill's line was not checked: %d %s", rec.Code, rec.Body)
	}
	ok(t, do(t, srv, "DELETE", "/api/bill?id="+itoa(saved.ID)+"&confirm=1", nil))
}

// Review: with no cross-origin check, any web page open in the same browser
// could POST a text/plain body to the loopback API and, for example, record a
// POD that releases a held line.
func TestCrossSiteWritesAreRefused(t *testing.T) {
	srv := newTestServer(t, filepath.Join(t.TempDir(), "data.json"))
	req := httptest.NewRequest("PUT", "/api/transporter", strings.NewReader(`{"name":"X","option":"rcm"}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a cross-site write answered %d: %s", rec.Code, rec.Body)
	}
}
