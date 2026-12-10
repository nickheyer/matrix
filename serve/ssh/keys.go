package ssh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"
)

// GenerateEd25519Signer generates a new ephemeral Ed25519 SSH host key signer.
func GenerateEd25519Signer() (ssh.Signer, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("ssh: generate ed25519 key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, fmt.Errorf("ssh: create ed25519 signer: %w", err)
	}
	return signer, nil
}

// LoadOrGenerateHostKey reads an OpenSSH private key PEM file from path, or
// generates and atomically persists a new Ed25519 host key with 0600
// permissions if path does not yet exist.
func LoadOrGenerateHostKey(path string) (ssh.Signer, error) {
	if path == "" {
		return nil, errors.New("ssh: host key path must not be empty")
	}
	cleanPath := filepath.Clean(path)

	signer, err := readAndParseHostKey(cleanPath)
	if err == nil {
		return signer, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	dir := filepath.Dir(cleanPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ssh: create host key directory: %w", err)
	}

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("ssh: generate ed25519 host key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, fmt.Errorf("ssh: marshal ed25519 host key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(block)

	tmpFile, err := os.CreateTemp(dir, ".matrix-ssh-hostkey-*")
	if err != nil {
		return nil, fmt.Errorf("ssh: create temp host key in %q: %w", dir, err)
	}
	tmpPath := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return nil, fmt.Errorf("ssh: chmod temp host key %q: %w", tmpPath, err)
	}
	if _, err := tmpFile.Write(pemBytes); err != nil {
		_ = tmpFile.Close()
		return nil, fmt.Errorf("ssh: write temp host key %q: %w", tmpPath, err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return nil, fmt.Errorf("ssh: sync temp host key %q: %w", tmpPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		return nil, fmt.Errorf("ssh: close temp host key %q: %w", tmpPath, err)
	}

	if err := os.Link(tmpPath, cleanPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return readAndParseHostKey(cleanPath)
		}
		return nil, fmt.Errorf("ssh: link host key %q: %w", cleanPath, err)
	}

	signer, err = ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, fmt.Errorf("ssh: create ed25519 signer: %w", err)
	}
	return signer, nil
}

func readAndParseHostKey(cleanPath string) (ssh.Signer, error) {
	info, err := os.Stat(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("ssh: stat host key %q: %w", cleanPath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("ssh: host key %q is not a regular file", cleanPath)
	}
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, fmt.Errorf("ssh: read host key %q: %w", cleanPath, err)
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("ssh: parse host key %q: %w", cleanPath, err)
	}
	return signer, nil
}

// AuthorizedKeysCallback parses OpenSSH authorized_keys data and returns a
// PublicKeyCallback suitable for [Config.PublicKeyCallback].
//
// Entries that specify OpenSSH key options (such as command=, no-pty, from=, or
// restrict) are rejected with an explicit error so restrictive key options are
// never silently ignored.
func AuthorizedKeysCallback(authorizedKeys []byte) (func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error), error) {
	allowed := make(map[string]string)

	lines := bytes.Split(authorizedKeys, []byte{'\n'})
	for i, rawLine := range lines {
		line := bytes.TrimSpace(bytes.TrimSuffix(rawLine, []byte{'\r'}))
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		pub, _, options, _, err := ssh.ParseAuthorizedKey(line)
		if err != nil {
			return nil, fmt.Errorf("ssh: parse authorized_keys line %d: %w", i+1, err)
		}
		if len(options) > 0 {
			return nil, fmt.Errorf("ssh: authorized_keys line %d specifies unsupported key options (%s)", i+1, strings.Join(options, ", "))
		}
		allowed[string(pub.Marshal())] = ssh.FingerprintSHA256(pub)
	}

	if len(allowed) == 0 {
		return nil, errors.New("ssh: no authorized keys found")
	}

	return func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if key == nil {
			return nil, fmt.Errorf("ssh: missing public key for user %q", conn.User())
		}
		fp, ok := allowed[string(key.Marshal())]
		if !ok {
			return nil, fmt.Errorf("ssh: unauthorized public key for user %q", conn.User())
		}
		return &ssh.Permissions{
			Extensions: map[string]string{
				"pubkey-fp": fp,
			},
		}, nil
	}, nil
}
