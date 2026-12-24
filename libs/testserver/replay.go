package testserver

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Recording is every request a recorded workspace handled, in the order its handlers ran (see
// Server.RecordWorkspaces). Replaying a prefix of it into a fresh server rebuilds the workspace as
// it was after that many requests.
type Recording struct {
	// Token is the token the workspace was created for, which sets its identity and modes.
	Token string
	// Seed starts the workspace's clock and random stream (see seededIDs).
	Seed     int64
	Requests []RecordedRequest
}

// RecordedRequest is one request a recorded workspace's handler ran for, and what it answered.
type RecordedRequest struct {
	// Seq numbers the requests from 1.
	Seq int
	// Host is WorkspaceHost or the name AddHost gave the host the request went to.
	Host string
	// Method, URI (path and query), Headers and Body are the request as the handler saw it.
	Method  string
	URI     string
	Headers http.Header
	Body    []byte
	// ClockOffsetMs is the shift of a request a hook sent (see Request.nowMilli).
	ClockOffsetMs int64

	StatusCode   int
	ResponseBody []byte
}

// recorder records a workspace's requests. Its lock is held while a handler runs, so that the
// recorded order is the order in which handlers changed the workspace and minted ids.
type recorder struct {
	mu       sync.Mutex
	token    string
	seed     int64
	requests []RecordedRequest
}

// serverRulePaths configure the server's rules rather than the workspace. They are not recorded:
// a replay must not set hooks again, as it replays the requests they sent.
var serverRulePaths = []string{"/__testserver/hook", "/__testserver/fault", "/__testserver/kill"}

// RecordWorkspaces makes the workspaces this server creates from now on deterministic and
// recorded: their ids and timestamps come from a seeded fake clock, their handlers run one at a
// time, and every request they handle, reads included, is kept for FakeWorkspace.Recording. Reads
// are kept because some advance state, such as a cluster that reaches RUNNING after a few GETs.
func (s *Server) RecordWorkspaces() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordWorkspaces = true
}

func newRecordedWorkspace(url, token string, seed int64) *FakeWorkspace {
	ws := newFakeWorkspace(url, token, newSeededIDs(seed))
	ws.recorder = &recorder{token: token, seed: seed}
	return ws
}

// sortIfRecorded sorts items by key in a recorded workspace, so that a replay builds them in the
// order the recording did. Other workspaces keep map order: some lists of the fake are in random
// order on purpose, as the backend's are.
func sortIfRecorded[T any](s *FakeWorkspace, items []T, key func(T) string) {
	if s.recorder != nil {
		slices.SortFunc(items, func(a, b T) int { return cmp.Compare(key(a), key(b)) })
	}
}

// Recording returns the requests the workspace handled so far. It is empty unless the workspace
// is recorded (see Server.RecordWorkspaces).
func (s *FakeWorkspace) Recording() Recording {
	if s.recorder == nil {
		return Recording{}
	}
	s.recorder.mu.Lock()
	defer s.recorder.mu.Unlock()
	return Recording{
		Token:    s.recorder.token,
		Seed:     s.recorder.seed,
		Requests: slices.Clone(s.recorder.requests),
	}
}

// record starts recording request, which goes to the handler next, and returns the function that
// records its response and lets the next handler run. A request with no workspace, or to an
// unrecorded one, is not recorded.
func (s *FakeWorkspace) record(host string, request *Request) func(EncodedResponse) {
	if s == nil || s.recorder == nil || slices.Contains(serverRulePaths, request.URL.Path) {
		return func(EncodedResponse) {}
	}
	rec := s.recorder
	rec.mu.Lock()
	offset, _ := request.Context.Value(clockOffsetKey{}).(int64)
	index := len(rec.requests)
	rec.requests = append(rec.requests, RecordedRequest{
		Seq:           index + 1,
		Host:          host,
		Method:        request.Method,
		URI:           request.URL.RequestURI(),
		Headers:       request.Headers.Clone(),
		Body:          bytes.Clone(request.Body),
		ClockOffsetMs: offset,
	})
	return func(resp EncodedResponse) {
		rec.requests[index].StatusCode = resp.StatusCode
		rec.requests[index].ResponseBody = bytes.Clone(resp.Body)
		rec.mu.Unlock()
	}
}

// Replay rebuilds a recorded workspace on s from the first k requests of rec: it creates the
// workspace with rec's seed and sends the requests, in order, through s's handlers in memory. s
// must have the handlers, URL, CompactJSON and ResponseCallback setup of the server that recorded
// rec, and no workspace for rec's token yet: responses and the snapshot embed the URL, so in
// practice both are in-memory servers, as a loopback server listens on a random port. The
// workspace is recorded again, so it can be replayed in turn.
//
// What a recorded server keeps outside its workspaces is not replayed: presigned URL keys and SQL
// statement ids are numbered across the server's workspaces, so a recording made on a server with
// several workspaces may not replay. The OpenSSH encoding of the SSH tunnel host key takes a random
// check number, and a request the client canceled is recorded without the answer the handler would
// have given; a replay differs there too. A recipient's activation request carries no token of the
// provider workspace it changes, so it is not in that workspace's recording.
//
// Replay fails on the first request answered differently than when it was recorded, which is
// where the fake stopped being deterministic.
func (s *Server) Replay(ctx context.Context, rec Recording, k int) (*FakeWorkspace, error) {
	if k < 0 || k > len(rec.Requests) {
		return nil, fmt.Errorf("replay: k is %d, the recording has %d requests", k, len(rec.Requests))
	}
	key := workspaceKeyForToken(rec.Token)
	s.mu.Lock()
	if _, ok := s.fakeWorkspaces[key]; ok {
		s.mu.Unlock()
		return nil, errors.New("replay: the server already has a workspace for the recording's token")
	}
	ws := newRecordedWorkspace(s.URL, rec.Token, rec.Seed)
	s.fakeWorkspaces[key] = ws
	s.mu.Unlock()

	transport := s.RoundTripper()
	for _, recorded := range rec.Requests[:k] {
		if err := s.replayRequest(ctx, transport, recorded); err != nil {
			return ws, fmt.Errorf("replay: request %d, %s %s: %w", recorded.Seq, recorded.Method, recorded.URI, err)
		}
	}
	return ws, nil
}

func (s *Server) replayRequest(ctx context.Context, transport http.RoundTripper, recorded RecordedRequest) error {
	base := s.URL
	if recorded.Host != WorkspaceHost {
		base = s.HostURLs()[recorded.Host]
		if base == "" {
			return fmt.Errorf("the server has no host %q", recorded.Host)
		}
	}
	if recorded.ClockOffsetMs != 0 {
		ctx = context.WithValue(ctx, clockOffsetKey{}, recorded.ClockOffsetMs)
	}
	req, err := http.NewRequestWithContext(ctx, recorded.Method, base+recorded.URI, bytes.NewReader(recorded.Body))
	if err != nil {
		return err
	}
	req.Header = recorded.Headers.Clone()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != recorded.StatusCode || !bytes.Equal(body, recorded.ResponseBody) {
		return fmt.Errorf("answered %d %s, recorded %d %s", resp.StatusCode, body, recorded.StatusCode, recorded.ResponseBody)
	}
	return nil
}

// VerifyReplay replays all of rec on fresh, a new server set up like the one that recorded it, and
// checks that this rebuilds the workspace whose Snapshot is want.
func VerifyReplay(ctx context.Context, fresh *Server, rec Recording, want string) error {
	ws, err := fresh.Replay(ctx, rec, len(rec.Requests))
	if err != nil {
		return err
	}
	return diffSnapshots(want, ws.Snapshot())
}

// diffSnapshots returns an error showing the first lines where got differs from want.
func diffSnapshots(want, got string) error {
	if want == got {
		return nil
	}
	wantLines := strings.Split(want, "\n")
	gotLines := strings.Split(got, "\n")
	i := 0
	for i < len(wantLines) && i < len(gotLines) && wantLines[i] == gotLines[i] {
		i++
	}
	start := max(0, i-3)
	return fmt.Errorf("replayed workspace differs at snapshot line %d:\n--- want\n%s\n+++ got\n%s", i+1,
		strings.Join(wantLines[start:min(len(wantLines), i+3)], "\n"),
		strings.Join(gotLines[start:min(len(gotLines), i+3)], "\n"))
}

// Snapshot returns the workspace's whole state as text, every field included, with map keys in
// sorted order, so that two workspaces built by the same requests have equal snapshots.
func (s *FakeWorkspace) Snapshot() string {
	defer s.LockUnlock()()
	var b strings.Builder
	writeSnapshot(&b, reflect.ValueOf(s).Elem(), "", map[uintptr]bool{})
	return b.String()
}

var (
	timeType     = reflect.TypeFor[time.Time]()
	recorderType = reflect.TypeFor[*recorder]()
)

// writeSnapshot writes v. It reads unexported fields too, through the reflect accessors that
// allow it (Int, String, ...), never Interface. Locks, functions and channels hold no state worth
// comparing and are left out; so is the recorder, which a replayed prefix differs in.
func writeSnapshot(b *strings.Builder, v reflect.Value, indent string, onPath map[uintptr]bool) {
	if v.Type() == timeType {
		// wall and ext; loc is a pointer into the time package's zone data.
		fmt.Fprintf(b, "time(%d,%d)", v.Field(0).Uint(), v.Field(1).Int())
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		b.WriteString(strconv.FormatBool(v.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		b.WriteString(strconv.FormatInt(v.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		b.WriteString(strconv.FormatUint(v.Uint(), 10))
	case reflect.Float32, reflect.Float64:
		b.WriteString(strconv.FormatFloat(v.Float(), 'g', -1, 64))
	case reflect.Complex64, reflect.Complex128:
		b.WriteString(strconv.FormatComplex(v.Complex(), 'g', -1, 128))
	case reflect.String:
		b.WriteString(strconv.Quote(v.String()))
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			b.WriteString("nil")
			return
		}
		if v.Type().Elem().Kind() == reflect.Uint8 && v.Kind() == reflect.Slice {
			b.WriteString(strconv.Quote(string(v.Bytes())))
			return
		}
		b.WriteString("[\n")
		for i := range v.Len() {
			b.WriteString(indent + "  ")
			writeSnapshot(b, v.Index(i), indent+"  ", onPath)
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	case reflect.Map:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		type entry struct{ key, value string }
		var entries []entry
		iter := v.MapRange()
		for iter.Next() {
			var key, value strings.Builder
			writeSnapshot(&key, iter.Key(), "", onPath)
			writeSnapshot(&value, iter.Value(), indent+"  ", onPath)
			entries = append(entries, entry{key.String(), value.String()})
		}
		slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.key, b.key) })
		b.WriteString("{\n")
		for _, e := range entries {
			b.WriteString(indent + "  " + e.key + ": " + e.value + "\n")
		}
		b.WriteString(indent + "}")
	case reflect.Pointer:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		if onPath[v.Pointer()] {
			b.WriteString("<cycle>")
			return
		}
		onPath[v.Pointer()] = true
		b.WriteString("&")
		writeSnapshot(b, v.Elem(), indent, onPath)
		delete(onPath, v.Pointer())
	case reflect.Interface:
		if v.IsNil() {
			b.WriteString("nil")
			return
		}
		b.WriteString(v.Elem().Type().String() + " ")
		writeSnapshot(b, v.Elem(), indent, onPath)
	case reflect.Struct:
		b.WriteString(v.Type().String() + "{\n")
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if skipInSnapshot(field.Type) {
				continue
			}
			b.WriteString(indent + "  " + field.Name + ": ")
			writeSnapshot(b, v.Field(i), indent+"  ", onPath)
			b.WriteString("\n")
		}
		b.WriteString(indent + "}")
	default:
		// Functions, channels and unsafe pointers are skipped by skipInSnapshot where they are
		// fields; elsewhere only their kind is written.
		b.WriteString("<" + v.Kind().String() + ">")
	}
}

func skipInSnapshot(t reflect.Type) bool {
	kind := t.Kind()
	return kind == reflect.Func || kind == reflect.Chan || kind == reflect.UnsafePointer ||
		t.PkgPath() == "sync" || t == recorderType
}
