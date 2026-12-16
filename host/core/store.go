package core

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Phone is one iPhone that has been paired.
type Phone struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Secret string    `json:"secret"`
	Added  time.Time `json:"added"`
	Seen   time.Time `json:"seen"`
}

type Settings struct {
	KeepAwake bool `json:"keepAwake"`
}

type saved struct {
	Cert     string   `json:"cert"`
	Key      string   `json:"key"`
	Phones   []Phone  `json:"phones"`
	Settings Settings `json:"settings"`
}

// Store is what the PC app remembers, in one file only this user can open.
type Store struct {
	mu   sync.Mutex
	path string
	d    saved
	cert tls.Certificate
	fp   string
}

func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "pcremote.json")}
	b, err := os.ReadFile(s.path)
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &s.d); err != nil {
			return nil, err
		}
	case os.IsNotExist(err):
		s.d.Settings.KeepAwake = true
	default:
		return nil, err
	}
	if s.d.Cert == "" {
		if err := s.newIdentity(); err != nil {
			return nil, err
		}
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	s.cert, err = tls.X509KeyPair([]byte(s.d.Cert), []byte(s.d.Key))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(s.cert.Certificate[0])
	s.fp = hex.EncodeToString(sum[:])
	return s, nil
}

// newIdentity makes the certificate the phone checks on every connection, so
// it can tell this PC from anything pretending to be it.
func (s *Store) newIdentity() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return err
	}
	t := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "PC Remote"},
		DNSNames:     []string{"pcremote"},
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().AddDate(20, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	s.d.Cert = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	s.d.Key = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}))
	return nil
}

func (s *Store) save() error {
	b, err := json.MarshalIndent(s.d, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Fingerprint identifies this PC. It goes in the QR code.
func (s *Store) Fingerprint() string { return s.fp }

func (s *Store) Phones() []Phone {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Phone(nil), s.d.Phones...)
}

func (s *Store) addPhone(name string) (Phone, error) {
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	if name == "" {
		name = "iPhone"
	}
	p := Phone{ID: randHex(8), Name: name, Secret: randHex(32), Added: time.Now(), Seen: time.Now()}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Phones = append(s.d.Phones, p)
	return p, s.save()
}

func (s *Store) RemovePhone(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := s.d.Phones[:0:0]
	for _, p := range s.d.Phones {
		if p.ID != id {
			keep = append(keep, p)
		}
	}
	s.d.Phones = keep
	return s.save()
}

// check returns the phone if its proof is right for this connection's nonce.
func (s *Store) check(id, nonce, mac string) (Phone, bool) {
	got, err := hex.DecodeString(mac)
	if err != nil {
		return Phone{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.d.Phones {
		if p.ID != id {
			continue
		}
		if !hmac.Equal(got, Proof(p.Secret, nonce, s.fp)) {
			return Phone{}, false
		}
		s.d.Phones[i].Seen = time.Now()
		s.save()
		return p, true
	}
	return Phone{}, false
}

func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.d.Settings
}

func (s *Store) SetSettings(v Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Settings = v
	return s.save()
}

// Proof shows the phone knows the secret without ever sending it.
func Proof(secretHex, nonce, fingerprint string) []byte {
	k, _ := hex.DecodeString(secretHex)
	m := hmac.New(sha256.New, k)
	m.Write([]byte("pcremote-auth|" + nonce + "|" + fingerprint))
	return m.Sum(nil)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
