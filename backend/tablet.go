package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// ConnectionMode selects how the app talks to the tablet.
type ConnectionMode string

const (
	// ModeSSH tunnels every request over an SSH connection (no USB cable,
	// no web interface exposed on the network).
	ModeSSH ConnectionMode = "ssh"
	// ModeUSB talks to the tablet's USB web interface over HTTP.
	ModeUSB ConnectionMode = "usb"
)

// ConnectionConfig is what the frontend sends when connecting.
type ConnectionConfig struct {
	Mode    ConnectionMode `json:"mode"`
	Address string         `json:"address"` // USB mode only: e.g. 10.11.99.1
	SSH     SSHConfig      `json:"ssh"`
}

func (c ConnectionConfig) normalized() ConnectionConfig {
	if c.Mode == "" {
		c.Mode = ModeSSH
	}
	if c.Mode == ModeUSB && strings.TrimSpace(c.Address) == "" {
		c.Address = DefaultUSBAddress
	}
	c.SSH = c.SSH.withDefaults()
	return c
}

/*
Tablet is the single point of contact with the device.

USB mode keeps the historical behaviour: plain HTTP to the USB web interface.
SSH mode forwards the same HTTP requests over an SSH channel, so the tablet's
web server never has to be reachable from this machine.
*/
type Tablet struct {
	cfg     ConnectionConfig
	baseURL string

	transport http.RoundTripper
	sshClient *ssh.Client

	cleanups []func() error
	logf     func(format string, args ...any)
}

// Connect prepares a connection. It does not read any documents yet.
func Connect(cfg ConnectionConfig, logf func(format string, args ...any)) (*Tablet, error) {
	cfg = cfg.normalized()

	if logf == nil {
		logf = func(string, ...any) {}
	}

	t := &Tablet{cfg: cfg, logf: logf}

	switch cfg.Mode {
	case ModeUSB:
		addr := strings.TrimSpace(cfg.Address)
		if !IsIpValid(addr) {
			return nil, fmt.Errorf("the IP address %q is invalid", addr)
		}
		t.baseURL = "http://" + addr
		t.transport = &http.Transport{
			Dial: (&net.Dialer{Timeout: 5 * time.Second}).Dial,
		}
		logf("using the USB web interface at %s", t.baseURL)

	case ModeSSH:
		client, err := DialSSH(cfg.SSH)
		if err != nil {
			return nil, err
		}
		t.sshClient = client
		t.transport = sshTransport(client)

		apiAddr, err := t.discoverAPI(cfg.SSH)
		if err != nil {
			t.Close()
			return nil, err
		}
		t.baseURL = "http://" + apiAddr
		logf("ssh: connected to %s@%s:%d, export API tunnelled from %s", cfg.SSH.User, cfg.SSH.Host, cfg.SSH.Port, apiAddr)

	default:
		return nil, fmt.Errorf("unknown connection mode %q", cfg.Mode)
	}

	return t, nil
}

// BaseURL is the effective address of the tablet's export API.
func (t *Tablet) BaseURL() string { return t.baseURL }

// Mode reports how this Tablet is connected.
func (t *Tablet) Mode() ConnectionMode { return t.cfg.Mode }

// HTTP returns a client sharing this connection with the given total timeout
// (0 means no total timeout; connection setup is always bounded).
func (t *Tablet) HTTP(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: t.transport,
		Timeout:   timeout,
	}
}

// Close tears down the connection and undoes anything done to reach the API.
func (t *Tablet) Close() error {
	var firstErr error
	for i := len(t.cleanups) - 1; i >= 0; i-- {
		if err := t.cleanups[i](); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	t.cleanups = nil

	if tr, ok := t.transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
	if t.sshClient != nil {
		if err := t.sshClient.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		t.sshClient = nil
	}
	return firstErr
}

/* ---------------------------------------------------------------- */
/* SSH plumbing                                                      */
/* ---------------------------------------------------------------- */

// sshTransport dials every HTTP connection through the SSH connection, so no
// TCP port of the tablet has to be reachable from this machine.
func sshTransport(client *ssh.Client) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			type result struct {
				conn net.Conn
				err  error
			}
			ch := make(chan result, 1)
			go func() {
				c, err := client.Dial(network, addr)
				ch <- result{c, err}
			}()
			select {
			case r := <-ch:
				return r.conn, r.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
		DisableKeepAlives:     true,
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       0,
		ResponseHeaderTimeout: 0,
		TLSHandshakeTimeout:   0,
	}
}

// runSSH executes a shell command on the tablet and returns its combined output.
func (t *Tablet) runSSH(cmd string, timeout time.Duration) (string, error) {
	if t.sshClient == nil {
		return "", errors.New("ssh: not connected")
	}

	sess, err := t.sshClient.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()

	var buf bytes.Buffer
	sess.Stdout = &buf
	sess.Stderr = &buf

	done := make(chan error, 1)
	go func() { done <- sess.Run(cmd) }()

	select {
	case err = <-done:
	case <-time.After(timeout):
		sess.Signal(ssh.SIGKILL)
		return buf.String(), fmt.Errorf("command %q timed out after %s", cmd, timeout)
	}

	return buf.String(), err
}

// apiAnswers reports whether the export API answers on addr ("host:port").
func (t *Tablet) apiAnswers(addr string) bool {
	client := &http.Client{Transport: t.transport, Timeout: 15 * time.Second}
	req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/documents/", &bytes.Buffer{})
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return false
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false
	}

	var probe []map[string]any
	return json.Unmarshal(body, &probe) == nil
}

/*
discoverAPI finds the address of xochitl's local export server on the tablet.

The server is started by xochitl itself and normally only listens while the
tablet believes a USB cable is attached. We try every address the tablet owns
plus the USB gadget address, and — if allowed — bring that address up so the
server starts even without a cable.
*/
func (t *Tablet) discoverAPI(cfg SSHConfig) (string, error) {
	port := cfg.APIPort

	candidates := t.apiCandidates(port)
	for _, addr := range candidates {
		if t.apiAnswers(addr) {
			return addr, nil
		}
	}

	if cfg.EnableWebInterface {
		usbAddr := net.JoinHostPort(DefaultUSBAddress, itoa(port))
		added, err := t.ensureUSBAddress()
		if err != nil {
			t.logf("ssh: could not bring %s up: %v", DefaultUSBAddress, err)
		}
		if added {
			// xochitl needs a moment to notice the address and start listening.
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				if t.apiAnswers(usbAddr) {
					t.logf("ssh: export API started on %s (usb0 address added for this session)", usbAddr)
					return usbAddr, nil
				}
				time.Sleep(500 * time.Millisecond)
			}
		}
	}

	enabled := "unknown"
	if out, err := t.runSSH("grep -i '^WebInterfaceEnabled' /home/root/.config/remarkable/xochitl.conf 2>/dev/null", 10*time.Second); err == nil {
		enabled = strings.TrimSpace(out)
		if enabled == "" {
			enabled = "not set"
		}
	}

	return "", fmt.Errorf(
		"ssh: connected, but the tablet's export API is not answering (tried %s).\n"+
			"xochitl only serves the export API while the USB web interface is enabled "+
			"(tablet setting: Settings → Storage → USB web interface) and it believes a USB cable is attached.\n"+
			"Tablet reports: %s\n"+
			"Either enable the setting on the device, or tick \"Enable web interface automatically\" so a temporary 10.11.99.1/32 address is assigned to usb0 for the session.",
		strings.Join(candidates, ", "), enabled,
	)
}

func (t *Tablet) apiCandidates(port int) []string {
	seen := map[string]bool{}
	candidates := []string{}
	add := func(host string) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		addr := net.JoinHostPort(host, itoa(port))
		if !seen[addr] {
			seen[addr] = true
			candidates = append(candidates, addr)
		}
	}

	add("127.0.0.1")
	add(DefaultUSBAddress)

	// Addresses the tablet has on any interface (wi-fi, ethernet, usb).
	if out, err := t.runSSH("ip -4 -o addr show 2>/dev/null", 10*time.Second); err == nil {
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			for i, f := range fields {
				if f == "inet" && i+1 < len(fields) {
					host := strings.SplitN(fields[i+1], "/", 2)[0]
					add(host)
				}
			}
		}
	}

	return candidates
}

// ensureUSBAddress makes xochitl start its export server without a cable.
func (t *Tablet) ensureUSBAddress() (bool, error) {
	out, _ := t.runSSH("ip -4 -o addr show dev usb0 2>/dev/null", 10*time.Second)
	if strings.Contains(out, DefaultUSBAddress) {
		return true, nil
	}

	if _, err := t.runSSH("ip addr add "+DefaultUSBAddress+"/32 dev usb0", 10*time.Second); err != nil {
		return false, err
	}

	t.logf("ssh: added %s/32 to usb0 (removed when the app disconnects)", DefaultUSBAddress)
	t.cleanups = append(t.cleanups, func() error {
		_, err := t.runSSH("ip addr del "+DefaultUSBAddress+"/32 dev usb0", 10*time.Second)
		return err
	})

	return true, nil
}

const userAgent = "Mozilla/5.0 (U; Linux x86_64; en-US) Gecko/20100101 Firefox/133.0"

func itoa(i int) string { return fmt.Sprintf("%d", i) }
