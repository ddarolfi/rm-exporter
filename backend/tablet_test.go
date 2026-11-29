package backend

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

/* ---------------------------------------------------------------- */
/* A stand-in for the tablet: a fake export API plus an SSH server    */
/* that can only reach it through a forwarded channel.               */
/* ---------------------------------------------------------------- */

const (
	testUser     = "root"
	testPassword = "secret"
)

type testDoc struct {
	ID       string
	Parent   string
	Type     string
	Name     string
	Modified string
}

var testDocs = []testDoc{
	{ID: "root-only", Parent: "", Type: "DocumentType", Name: "Welcome", Modified: "2024-10-01T10:00:00.000Z"},
	{ID: "folder-1", Parent: "", Type: "CollectionType", Name: "Notes", Modified: "2024-10-02T10:00:00.000Z"},
	{ID: "dash-note", Parent: "folder-1", Type: "DocumentType", Name: "Dash Note", Modified: "2024-10-03T10:00:00.000Z"},
	{ID: "slash-note", Parent: "folder-1", Type: "DocumentType", Name: "a/b note", Modified: "2024-10-04T10:00:00.000Z"},
}

func fakeDocs(t *testing.T, dir string) http.Handler {
	t.Helper()
	mux := http.NewServeMux()

	list := func(w http.ResponseWriter, id string) {
		out := []map[string]any{}
		for _, d := range testDocs {
			if d.Parent != id {
				continue
			}
			out = append(out, map[string]any{
				"ID":             d.ID,
				"Parent":         d.Parent,
				"Type":           d.Type,
				"VissibleName":   d.Name,
				"ModifiedClient": d.Modified,
				"Bookmarked":     false,
				"fileType":       "notebook",
			})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	}

	mux.HandleFunc("/documents/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST on /documents/, got %s", r.Method)
		}
		list(w, strings.TrimPrefix(r.URL.Path, "/documents/"))
	})
	mux.HandleFunc("/documents", func(w http.ResponseWriter, r *http.Request) { list(w, "") })

	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/download/"), "/")
		if len(parts) != 2 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		fmt.Fprintf(w, "fake %s for %s", parts[1], parts[0])
	})

	return mux
}

// fakeIPOutput mimics `ip -4 -o addr show` on a tablet on wi-fi.
var fakeIPOutput = strings.Join([]string{
	"1: lo    inet 127.0.0.1/8 scope host lo\\       valid_lft forever preferred_lft forever",
	"2: wlan0    inet 192.168.0.42/24 brd 192.168.0.255 scope global wlan0\\       valid_lft forever preferred_lft forever",
	"3: usb0    inet 10.11.99.1/32 scope global usb0\\       valid_lft forever preferred_lft forever",
}, "\n")

// sshTestServer accepts password auth and forwards direct-tcpip channels to
// the fake API. Nothing but the forwarded port is reachable.
type sshTestServer struct {
	addr     string
	hostKey  ssh.Signer
	apiAddr  string // host:port of the fake API
	mu       sync.Mutex
	commands []string
	closed   bool
}

func startSSHTestServer(t *testing.T, apiAddr string) *sshTestServer {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generating host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := &sshTestServer{addr: ln.Addr().String(), hostKey: signer, apiAddr: apiAddr}

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == testUser && string(pass) == testPassword {
				return nil, nil
			}
			return nil, fmt.Errorf("denied")
		},
	}
	cfg.AddHostKey(signer)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.handleConn(conn, cfg)
		}
	}()

	t.Cleanup(func() {
		srv.mu.Lock()
		srv.closed = true
		srv.mu.Unlock()
		ln.Close()
	})

	return srv
}

func (s *sshTestServer) handleConn(conn net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		conn.Close()
		return
	}
	go ssh.DiscardRequests(reqs)

	for newChan := range chans {
		switch newChan.ChannelType() {
		case "direct-tcpip":
			go s.handleDirect(newChan)
		case "session":
			go s.handleSession(newChan)
		default:
			newChan.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func (s *sshTestServer) handleDirect(newChan ssh.NewChannel) {
	var payload struct {
		DestAddr string
		DestPort uint32
		OrigAddr string
		OrigPort uint32
	}
	if err := ssh.Unmarshal(newChan.ExtraData(), &payload); err != nil {
		newChan.Reject(ssh.ConnectionFailed, "bad payload")
		return
	}

	want, wantPort, _ := net.SplitHostPort(s.apiAddr)
	wantNum, _ := strconv.Atoi(wantPort)
	if payload.DestAddr != want || int(payload.DestPort) != wantNum {
		s.mu.Lock()
		s.commands = append(s.commands, "refused direct-tcpip "+net.JoinHostPort(payload.DestAddr, strconv.Itoa(int(payload.DestPort))))
		s.mu.Unlock()
		newChan.Reject(ssh.Prohibited, "only the local API is reachable")
		return
	}

	target, err := net.Dial("tcp", s.apiAddr)
	if err != nil {
		newChan.Reject(ssh.ConnectionFailed, err.Error())
		return
	}

	ch, reqs, err := newChan.Accept()
	if err != nil {
		target.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	go func() { io.Copy(target, ch); target.Close() }()
	go func() { io.Copy(ch, target); ch.Close() }()
}

func (s *sshTestServer) handleSession(newChan ssh.NewChannel) {
	ch, reqs, err := newChan.Accept()
	if err != nil {
		return
	}
	go func() {
		defer ch.Close()
		for req := range reqs {
			switch req.Type {
			case "exec":
				cmd := string(req.Payload[4:])
				s.mu.Lock()
				s.commands = append(s.commands, cmd)
				s.mu.Unlock()

				req.Reply(true, nil)
				if strings.Contains(cmd, "ip -4 -o addr show") {
					ch.Write([]byte(fakeIPOutput + "\n"))
				}
				status := struct{ Status uint32 }{0}
				ch.SendRequest("exit-status", false, ssh.Marshal(&status))
				return
			default:
				req.Reply(true, nil)
			}
		}
	}()
}

func (s *sshTestServer) hostPort(t *testing.T) (string, int) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(s.addr)
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	port, _ := strconv.Atoi(portStr)
	return host, port
}

func (s *sshTestServer) commandsRun() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.commands...)
}

// fakeAPI starts the fake export API and returns it with its host/port.
func fakeAPI(t *testing.T) (*httptest.Server, string, int) {
	t.Helper()
	dir := t.TempDir()
	srv := httptest.NewServer(fakeDocs(t, dir))
	t.Cleanup(srv.Close)

	host, portStr, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	port, _ := strconv.Atoi(portStr)
	if host != "127.0.0.1" {
		t.Fatalf("unexpected host %s", host)
	}
	return srv, host, port
}

/* ---------------------------------------------------------------- */
/* Tests                                                             */
/* ---------------------------------------------------------------- */

func TestSSHConnectionReadsAndExports(t *testing.T) {
	_, _, apiPort := fakeAPI(t)
	sshSrv := startSSHTestServer(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(apiPort)))

	host, sshPort := sshSrv.hostPort(t)
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")

	var logs []string
	var logMu sync.Mutex
	logf := func(format string, args ...any) {
		logMu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		logMu.Unlock()
	}

	tablet, err := Connect(ConnectionConfig{
		Mode: ModeSSH,
		SSH: SSHConfig{
			Host:           host,
			Port:           sshPort,
			User:           testUser,
			Password:       testPassword,
			APIPort:        apiPort,
			KnownHostsPath: knownHosts,
		},
	}, logf)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer tablet.Close()

	if tablet.Mode() != ModeSSH {
		t.Fatalf("mode = %q", tablet.Mode())
	}
	// The API must have been found on one of the tablet's own addresses.
	if !strings.HasPrefix(tablet.BaseURL(), "http://192.168.0.42:") && !strings.HasPrefix(tablet.BaseURL(), "http://127.0.0.1:") {
		t.Fatalf("unexpected base URL %q", tablet.BaseURL())
	}

	// Trust on first use must have recorded the host key.
	data, err := os.ReadFile(knownHosts)
	if err != nil {
		t.Fatalf("known_hosts: %v", err)
	}
	if !strings.Contains(string(data), "127.0.0.1") {
		t.Fatalf("known_hosts not written: %q", string(data))
	}

	// Document tree, read entirely through SSH.
	reader := RmReader{}
	if err := reader.Read(tablet); err != nil {
		t.Fatalf("Read: %v", err)
	}

	root := reader.GetFolder("")
	if len(root) != 2 {
		t.Fatalf("root has %d items, want 2: %+v", len(root), root)
	}

	notes := reader.GetFolder("folder-1")
	if len(notes) != 2 {
		t.Fatalf("folder-1 has %d items, want 2", len(notes))
	}

	selection := NewFileSelection(reader.GetChildrenMap())
	selection.Select("folder-1", true)
	checked := reader.GetCheckedFiles(&selection)
	if len(checked) != 2 {
		t.Fatalf("checked %d files, want 2", len(checked))
	}
	for _, f := range checked {
		if f.DisplayPath == nil {
			t.Fatalf("missing display path for %s", f.Id)
		}
	}

	// The wails logger needs a live app context, so capture logs here instead.
	oldLogf, oldDebugf := exportLogf, exportDebugf
	exportLogf = func(ctx context.Context, format string, args ...any) { t.Logf(format, args...) }
	exportDebugf = exportLogf
	t.Cleanup(func() { exportLogf, exportDebugf = oldLogf, oldDebugf })

	// Export one note as PDF and one as rmdoc.
	outDir := t.TempDir()
	export := InitExport(context.Background(), RmExportOptions{
		Pdf:               true,
		Rmdoc:             true,
		Location:          outDir,
		PreserveDirStruct: true,
		TimeoutSeconds:    30,
	}, checked, tablet)

	var exported []string
	export.Export(
		func(item DocInfo) {},
		func(item DocInfo) { exported = append(exported, item.Id) },
		func(item DocInfo, err error) { t.Fatalf("export of %s failed: %v", item.Id, err) },
	)

	if len(exported) != 2 {
		t.Fatalf("finished %d items, want 2", len(exported))
	}

	found := []string{}
	filepath.Walk(outDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			found = append(found, path)
		}
		return nil
	})
	if len(found) != 4 { // 2 notes x (pdf + rmdoc)
		t.Fatalf("expected 4 downloaded files, got %d: %v", len(found), found)
	}

	// Verify content came from the fake API over the tunnel.
	content, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	if !bytes.HasPrefix(content, []byte("fake ")) {
		t.Fatalf("unexpected export content: %q", content)
	}

	// Sanity: the tablet was asked for its addresses over SSH.
	if len(sshSrv.commandsRun()) == 0 {
		t.Fatal("expected at least one command over ssh")
	}
}

func TestSSHRefusesWrongPassword(t *testing.T) {
	_, _, apiPort := fakeAPI(t)
	sshSrv := startSSHTestServer(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(apiPort)))
	host, sshPort := sshSrv.hostPort(t)

	_, err := Connect(ConnectionConfig{
		Mode: ModeSSH,
		SSH: SSHConfig{
			Host:           host,
			Port:           sshPort,
			User:           testUser,
			Password:       "wrong",
			APIPort:        apiPort,
			KnownHostsPath: filepath.Join(t.TempDir(), "known_hosts"),
		},
	}, nil)
	if err == nil {
		t.Fatal("expected an authentication error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "handshake") && !strings.Contains(strings.ToLower(err.Error()), "unable to authenticate") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSSHStrictHostKeyRequiresKnownEntry(t *testing.T) {
	_, _, apiPort := fakeAPI(t)
	sshSrv := startSSHTestServer(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(apiPort)))
	host, sshPort := sshSrv.hostPort(t)

	_, err := Connect(ConnectionConfig{
		Mode: ModeSSH,
		SSH: SSHConfig{
			Host:           host,
			Port:           sshPort,
			User:           testUser,
			Password:       testPassword,
			APIPort:        apiPort,
			StrictHostKey:  true,
			KnownHostsPath: filepath.Join(t.TempDir(), "known_hosts"),
		},
	}, nil)
	if err == nil {
		t.Fatal("expected the unknown host key to be refused in strict mode")
	}
	if !strings.Contains(err.Error(), "host key") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestConnectRejectsInvalidInput(t *testing.T) {
	if _, err := Connect(ConnectionConfig{Mode: ModeUSB, Address: "not-an-ip"}, nil); err == nil {
		t.Fatal("expected an error for an invalid USB address")
	}
	if _, err := Connect(ConnectionConfig{Mode: ModeSSH, SSH: SSHConfig{Host: "127.0.0.1", Port: 1}}, nil); err == nil {
		t.Fatal("expected a connection error on a closed port")
	}
}

func TestUSBModeStillUsesPlainHTTP(t *testing.T) {
	_, _, apiPort := fakeAPI(t)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(apiPort))

	tablet, err := Connect(ConnectionConfig{Mode: ModeUSB, Address: "127.0.0.1"}, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	// The fake API is on a random port, so point the tablet at it directly.
	tablet.baseURL = "http://" + addr
	defer tablet.Close()

	if tablet.sshClient != nil {
		t.Fatal("USB mode must not open an SSH connection")
	}

	reader := RmReader{}
	if err := reader.Read(tablet); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(reader.GetFolder("")) != 2 {
		t.Fatalf("unexpected root: %+v", reader.GetFolder(""))
	}
}

func TestIsHostValid(t *testing.T) {
	valid := []string{"10.11.99.1", "remarkable.local", "rm2.tailnet.ts.net", "localhost"}
	invalid := []string{"", "  ", "-bad", "bad host", "host:22"}

	for _, s := range valid {
		if !IsHostValid(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range invalid {
		if IsHostValid(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}
