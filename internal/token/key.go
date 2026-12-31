package token

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// Algorithm is the one of our signatures. TS 33.210 §6.3.3: `"alg" parameter
// ES256 (ECDSA using P-256 and SHA-256) shall be supported`.
const Algorithm = "ES256"

// Key signs the tokens. The private part never leaves this type.
type Key struct {
	private *ecdsa.PrivateKey
	header  string // the JOSE header, encoded

	ID     string // kid: the start of the SHA-256 of the public key
	Public string // PEM, for the NFs that check the tokens
}

// LoadKey reads a P-256 private key in PEM, PKCS #8 or SEC 1. The errors never
// have a part of the file.
func LoadKey(path string) (*Key, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Of the open file, so that it cannot be changed for another one in between.
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	// Whoever reads the key can make tokens for everything. If the file is of
	// another user, such as root, its group is how we may read it: that is so with
	// LoadCredential of systemd.
	bad := os.FileMode(0o077)
	if s, ok := info.Sys().(*syscall.Stat_t); ok && int(s.Uid) != os.Geteuid() {
		bad = 0o037
	}
	if m := info.Mode().Perm(); m&bad != 0 {
		return nil, fmt.Errorf("%s can be read or changed by other users (mode %04o): use chmod 600", path, m)
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil, err
	}
	private, err := parseKey(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return newKey(private)
}

func parseKey(b []byte) (*ecdsa.PrivateKey, error) {
	for {
		var block *pem.Block
		if block, b = pem.Decode(b); block == nil {
			return nil, errors.New("there is no private key in PEM")
		}
		var key any
		var err error
		switch block.Type {
		case "PRIVATE KEY":
			key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			key, err = x509.ParseECPrivateKey(block.Bytes)
		case "EC PARAMETERS": // openssl ecparam writes them first
			continue
		default:
			return nil, fmt.Errorf("it has a %.40q, not a private key without a password", block.Type)
		}
		if err != nil {
			return nil, errors.New("the private key cannot be read")
		}
		if k, ok := key.(*ecdsa.PrivateKey); ok && k.Curve == elliptic.P256() {
			return k, nil
		}
		return nil, errors.New("the key must be of the elliptic curve P-256, for " + Algorithm)
	}
}

func newKey(private *ecdsa.PrivateKey) (*Key, error) {
	der, err := x509.MarshalPKIXPublicKey(&private.PublicKey)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(der)
	k := &Key{private: private, ID: fmt.Sprintf("%x", sum[:8]),
		Public: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}
	h, err := json.Marshal(map[string]string{"alg": Algorithm, "typ": "JWT", "kid": k.ID})
	k.header = encode(h)
	return k, err
}

func encode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// Sign returns the claims as a JWT in the JWS Compact Serialization (RFC 7515
// §5.1 and §7.1).
func (k *Key) Sign(claims map[string]any) (string, error) {
	b, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	input := k.header + "." + encode(b)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, k.private, sum[:])
	if err != nil {
		return "", err
	}
	// RFC 7518 §3.4: R and S, 32 octets each, with their leading zeros.
	var sig [64]byte
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + encode(sig[:]), nil
}
