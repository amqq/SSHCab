package sshx

import (
	"crypto"
	"crypto/dsa" //nolint:staticcheck // only to reject PuTTY DSA keys with a clear message
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"github.com/kayrus/putty"
	"golang.org/x/crypto/ssh"
)

// ErrPassphraseRequired is returned when an encrypted key is given without passphrase.
var ErrPassphraseRequired = errors.New("private key is encrypted: a passphrase is required")

// ParseSigner parses an OpenSSH, PEM or PuTTY (.ppk) private key,
// decrypting it with passphrase when it is encrypted. A passphrase given
// for an unencrypted key is ignored.
func ParseSigner(key, passphrase string) (ssh.Signer, error) {
	if strings.TrimSpace(key) == "" {
		return nil, errors.New("private key is empty")
	}
	if isPPK(key) {
		k, _, _, err := parsePPK(key, passphrase)
		if err != nil {
			return nil, err
		}
		s, err := ssh.NewSignerFromKey(k)
		if err != nil {
			return nil, fmt.Errorf("invalid private key: %w", err)
		}
		return s, nil
	}
	s, err := parsePlain(key)
	if !errors.Is(err, ErrPassphraseRequired) || passphrase == "" {
		return s, err
	}
	s, err = ssh.ParsePrivateKeyWithPassphrase([]byte(key), []byte(passphrase))
	if err != nil {
		return nil, fmt.Errorf("cannot decrypt private key (wrong passphrase?): %w", err)
	}
	return s, nil
}

// NormalizeKey returns key in the form SSHCab stores. OpenSSH and PEM keys
// are returned unchanged. PuTTY (.ppk) keys are converted to the OpenSSH
// format, keeping the comment; an encrypted key is encrypted again with the
// same passphrase, so the stored passphrase stays valid.
func NormalizeKey(key, passphrase string) (string, error) {
	if !isPPK(key) {
		if _, err := ParseSigner(key, passphrase); err != nil {
			return "", err
		}
		return key, nil
	}
	k, comment, encrypted, err := parsePPK(key, passphrase)
	if err != nil {
		return "", err
	}
	var block *pem.Block
	if encrypted {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(k, comment, []byte(passphrase))
	} else {
		block, err = ssh.MarshalPrivateKey(k, comment)
	}
	if err != nil {
		return "", fmt.Errorf("convert the PuTTY key: %w", err)
	}
	return string(pem.EncodeToMemory(block)), nil
}

const ppkHeader = "PuTTY-User-Key-File-"

func isPPK(key string) bool { return strings.HasPrefix(strings.TrimSpace(key), ppkHeader) }

// parsePPK decodes a PuTTY key file (formats 1 to 3).
func parsePPK(key, passphrase string) (crypto.PrivateKey, string, bool, error) {
	pk, err := putty.New([]byte(strings.TrimSpace(key) + "\n"))
	if err != nil {
		return nil, "", false, fmt.Errorf("invalid PuTTY key: %w", err)
	}
	encrypted := pk.Encryption != "" && pk.Encryption != "none"
	if encrypted && passphrase == "" {
		return nil, "", false, ErrPassphraseRequired
	}
	var pass []byte
	if encrypted {
		pass = []byte(passphrase)
	}
	raw, err := pk.ParseRawPrivateKey(pass)
	if err != nil {
		if encrypted {
			return nil, "", false, fmt.Errorf("cannot decrypt private key (wrong passphrase?): %w", err)
		}
		return nil, "", false, fmt.Errorf("invalid PuTTY key: %w", err)
	}
	switch k := raw.(type) {
	case *ed25519.PrivateKey:
		return *k, pk.Comment, encrypted, nil
	case *rsa.PrivateKey, *ecdsa.PrivateKey, ed25519.PrivateKey:
		return k, pk.Comment, encrypted, nil
	case *dsa.PrivateKey:
		return nil, "", false, errors.New("DSA keys are not supported (OpenSSH turned them off); create an Ed25519 or RSA key")
	}
	return nil, "", false, fmt.Errorf("unsupported PuTTY key type %q", pk.Algo)
}

func parsePlain(key string) (ssh.Signer, error) {
	s, err := ssh.ParsePrivateKey([]byte(key))
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, ErrPassphraseRequired
		}
		return nil, fmt.Errorf("invalid private key: %w", err)
	}
	return s, nil
}

// KeyFingerprint returns the SHA256 fingerprint of a private key's public
// part, or "" if the key cannot be parsed.
func KeyFingerprint(key, passphrase string) string {
	s, err := ParseSigner(key, passphrase)
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(s.PublicKey())
}

// HostKeyFingerprint returns the SHA256 fingerprint of a stored host key
// (authorized_keys format), or "" if it is empty or invalid.
func HostKeyFingerprint(authorizedKey string) string {
	if authorizedKey == "" {
		return ""
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorizedKey))
	if err != nil {
		return ""
	}
	return pk.Type() + " " + ssh.FingerprintSHA256(pk)
}
