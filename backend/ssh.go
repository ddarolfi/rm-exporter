package backend

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	DefaultSSHPort          = 22
	DefaultSSHUser          = "root"
	DefaultAPIPort          = 80
	DefaultUSBAddress       = "10.11.99.1"
	DefaultConnectTimeoutS  = 15
	defaultKnownHostsSuffix = ".ssh/known_hosts"
)

/*
SSHConfig describes how to reach the tablet over SSH (Wi-Fi, Ethernet, USB
gadget networking or a tunnel — anything that gives a TCP route to port 22).

The tablet's export API (xochitl's local HTTP server) is never exposed to the
network in this mode: every request is tunnelled through the SSH connection.
*/
type SSHConfig struct {
	Host       string `json:"host"`       // hostname or IP of the tablet
	Port       int    `json:"port"`       // SSH port, default 22
	User       string `json:"user"`       // default "root"
	Password   string `json:"password"`   // SSH password (the one shown on the device)
	KeyPath    string `json:"keyPath"`    // private key file, alternative to Password
	Passphrase string `json:"passphrase"` // passphrase for KeyPath, if any

	// APIPort is the port of xochitl's local export server on the tablet.
	APIPort int `json:"apiPort"`

	// StrictHostKey requires the tablet's host key to already be present in
	// KnownHostsPath. When false an unknown key is trusted on first use
	// (OpenSSH's "accept-new"); a *changed* key is always refused.
	StrictHostKey  bool   `json:"strictHostKey"`
	KnownHostsPath string `json:"knownHostsPath"`

	// EnableWebInterface assigns 10.11.99.1/32 to usb0 for the duration of the
	// session when the export API is not reachable over the tablet's other
	// addresses. xochitl only starts its export server while it believes a USB
	// cable is attached; this makes it start without one. The address is
	// removed again on Close().
	EnableWebInterface bool `json:"enableWebInterface"`

	ConnectTimeoutSeconds int `json:"connectTimeoutSeconds"`
}

func (c SSHConfig) withDefaults() SSHConfig {
	if c.Port == 0 {
		c.Port = DefaultSSHPort
	}
	if c.User == "" {
		c.User = DefaultSSHUser
	}
	if c.APIPort == 0 {
		c.APIPort = DefaultAPIPort
	}
	if c.ConnectTimeoutSeconds <= 0 {
		c.ConnectTimeoutSeconds = DefaultConnectTimeoutS
	}
	if c.KnownHostsPath == "" {
		c.KnownHostsPath = filepath.Join(homeDir(), defaultKnownHostsSuffix)
	}
	return c
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:])
	}
	return p
}

// DialSSH opens a raw SSH connection to the tablet.
func DialSSH(cfg SSHConfig) (*ssh.Client, error) {
	cfg = cfg.withDefaults()

	if strings.TrimSpace(cfg.Host) == "" {
		return nil, errors.New("ssh: host is empty")
	}

	auth, err := buildAuthMethods(cfg)
	if err != nil {
		return nil, err
	}

	hostKey, err := hostKeyCallback(cfg)
	if err != nil {
		return nil, err
	}

	timeout := time.Duration(cfg.ConnectTimeoutSeconds) * time.Second
	addr := net.JoinHostPort(strings.TrimSpace(cfg.Host), strconv.Itoa(cfg.Port))

	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, fmt.Errorf(
			"ssh: cannot reach %s: %w\nCheck that SSH is enabled on the tablet (Settings → Help → About → Copyrights and licenses → ssh root@<ip>) and that this machine can reach it",
			addr, err,
		)
	}

	clientCfg := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            auth,
		HostKeyCallback: hostKey,
		Timeout:         timeout,
	}

	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, clientCfg)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("ssh: handshake with %s failed: %w", addr, err)
	}

	return ssh.NewClient(cc, chans, reqs), nil
}

func buildAuthMethods(cfg SSHConfig) ([]ssh.AuthMethod, error) {
	methods := []ssh.AuthMethod{}

	if cfg.KeyPath != "" {
		keyPath := expandHome(cfg.KeyPath)
		key, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("ssh: cannot read private key %s: %w", keyPath, err)
		}

		var signer ssh.Signer
		if cfg.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(key, []byte(cfg.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(key)
		}
		if err != nil {
			return nil, fmt.Errorf("ssh: cannot parse private key %s: %w", keyPath, err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}

	if cfg.Password != "" {
		methods = append(methods, ssh.Password(cfg.Password))
		// Some builds of the tablet's sshd answer with keyboard-interactive
		// instead of plain password auth.
		methods = append(methods, ssh.KeyboardInteractive(
			func(name, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = cfg.Password
				}
				return answers, nil
			},
		))
	}

	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if conn, err := net.Dial("unix", sock); err == nil {
			methods = append(methods, ssh.PublicKeysCallback(agent.NewClient(conn).Signers))
		}
	}

	if len(methods) == 0 {
		return nil, errors.New("ssh: no credentials given — set a password or a private key")
	}

	return methods, nil
}

/*
hostKeyCallback follows OpenSSH semantics: with StrictHostKey off, an unknown
host is accepted and remembered (trust on first use); a key that differs from
the remembered one is always rejected.
*/
func hostKeyCallback(cfg SSHConfig) (ssh.HostKeyCallback, error) {
	path := expandHome(cfg.KnownHostsPath)

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("ssh: cannot create %s: %w", filepath.Dir(path), err)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			return nil, fmt.Errorf("ssh: cannot create %s: %w", path, err)
		}
	}

	base, err := knownhosts.New(path)
	if err != nil {
		return nil, fmt.Errorf("ssh: cannot read known hosts %s: %w", path, err)
	}

	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := base(hostname, remote, key)
		if err == nil {
			return nil
		}

		var keyErr *knownhosts.KeyError
		if errors.As(err, &keyErr) && len(keyErr.Want) == 0 && !cfg.StrictHostKey {
			// Unknown host: remember it, like ssh -o StrictHostKeyChecking=accept-new.
			line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
			f, ferr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			if ferr != nil {
				return fmt.Errorf("ssh: host %s is not in %s and it could not be recorded: %w", hostname, path, ferr)
			}
			defer f.Close()
			if _, ferr := fmt.Fprintln(f, line); ferr != nil {
				return fmt.Errorf("ssh: cannot write %s: %w", path, ferr)
			}
			return nil
		}

		return fmt.Errorf(
			"ssh: host key verification failed for %s: %w (remove the stale entry from %s if the tablet was reflashed)",
			hostname, err, path,
		)
	}, nil
}
