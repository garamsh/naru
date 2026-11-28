package command_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/garamsh/naru/lib/identity"
)

// openPersonFile opens the person file under passphrase pw.
func openPersonFile(t *testing.T, file, pw string) identity.Person {
	t.Helper()
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	p, err := identity.DecryptPerson(pw, data)
	require.NoError(t, err)
	return p
}

// renewedKey is the key the renewal the fake signer was last asked for names.
func renewedKey(t *testing.T, f *fakeSigner) *ecdsa.PublicKey {
	t.Helper()
	var req identity.PersonRenewal
	require.NoError(t, json.Unmarshal(f.got["/v1/person-renew"], &req))
	csr, err := x509.ParseCertificateRequest(req.CSR)
	require.NoError(t, err)
	return csr.PublicKey.(*ecdsa.PublicKey)
}

func TestOperatorRenew_ReplacesThePersonFileWithANewKeyAndItsCertificateUnderTheSamePassphrase(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(caOf(t).cert)
	f := startFakeSigner(t, pool)
	file, pass := adminFile(t, identity.RoleReader, "pw")
	before := openPersonFile(t, file, "pw")

	text, err := run(t, "operator", "renew", "--identity", file, "--passphrase-file", pass, "--socket", f.socket)
	require.NoError(t, err, text)

	assert.Equal(t, identity.SerialOf(before.Cert), f.who["/v1/person-renew"].Serial, "signed with the file's certificate")
	after := openPersonFile(t, file, "pw")
	key := after.Key.(*ecdsa.PrivateKey)
	assert.False(t, key.PublicKey.Equal(before.Key.Public()), "a new key")
	assert.True(t, key.PublicKey.Equal(renewedKey(t, f)), "the one the renewal asked for")
	assert.True(t, after.Cert.PublicKey.(*ecdsa.PublicKey).Equal(&key.PublicKey), "with the certificate issued for it")
	assert.Equal(t, "admin", after.Cert.Subject.CommonName)
	info, err := os.Stat(file)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	assert.NoFileExists(t, file+".renewing", "the kept key goes once the file is replaced")
	assert.Contains(t, text, "is revoked")
}

func TestOperatorRenew_AskedAgainAfterALostAnswerAsksForTheSameKey(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(caOf(t).cert)
	f := startFakeSigner(t, pool)
	file, pass := adminFile(t, identity.RoleOperator, "pw")
	before, err := os.ReadFile(file)
	require.NoError(t, err)
	args := []string{"operator", "renew", "--identity", file, "--passphrase-file", pass, "--socket", f.socket}

	f.status = http.StatusBadGateway // the answer never arrives
	_, err = run(t, args...)
	require.Error(t, err)
	first := renewedKey(t, f)
	still, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, before, still, "the person file stays as it was")
	assert.FileExists(t, file+".renewing")

	f.status = http.StatusOK
	text, err := run(t, args...)
	require.NoError(t, err, text)
	assert.True(t, first.Equal(renewedKey(t, f)), "the same key, which the signer issues again")
	assert.True(t, openPersonFile(t, file, "pw").Key.Public().(*ecdsa.PublicKey).Equal(first))
}

func TestOperatorRenew_AKeptKeyOfAnotherCertificateIsNotAskedFor(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(caOf(t).cert)
	f := startFakeSigner(t, pool)
	file, pass := adminFile(t, identity.RoleOperator, "pw")
	other, _ := adminFile(t, identity.RoleOperator, "pw")
	stale, err := os.ReadFile(other) // a key kept for a renewal of another certificate
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file+".renewing", stale, 0o600))

	text, err := run(t, "operator", "renew", "--identity", file, "--passphrase-file", pass, "--socket", f.socket)
	require.NoError(t, err, text)
	assert.False(t, openPersonFile(t, other, "pw").Key.Public().(*ecdsa.PublicKey).Equal(renewedKey(t, f)))
}

func TestOperatorRenew_RefusesAnAnswerForAnotherKeyAndKeepsTheFile(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(caOf(t).cert)
	f := startFakeSigner(t, pool)
	f.otherKey = true
	file, pass := adminFile(t, identity.RoleOperator, "pw")
	before, err := os.ReadFile(file)
	require.NoError(t, err)

	_, err = run(t, "operator", "renew", "--identity", file, "--passphrase-file", pass, "--socket", f.socket)
	assert.ErrorContains(t, err, "not for the new key")
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestOperatorRenew_ThroughOrchPassesTheRequestTheFileSigned(t *testing.T) {
	f := newFakeOrch(t)
	op := newOperator(t, f, "operator")
	before := openPersonFile(t, op.person, "correct horse")

	text, err := run(t, op.args(f, "operator", "renew")...)
	require.NoError(t, err, text)
	require.Len(t, f.renewals, 1)
	who, _, err := identity.VerifyRequest(f.renewals[0], identity.ActionRenewPerson, op.pool, nil, time.Now())
	require.NoError(t, err, "a renewal the person file signed")
	assert.Equal(t, identity.SerialOf(before.Cert), who.Serial)
	assert.False(t, openPersonFile(t, op.person, "correct horse").Key.Public().(*ecdsa.PublicKey).Equal(before.Key.Public()))

	_, err = run(t, append(op.args(f, "operator", "renew"), "--socket", "/nowhere")...)
	assert.ErrorContains(t, err, "alternatives", "orch or the signer, not both")
}

// personAt writes a person file whose certificate ends at notAfter, and its passphrase file.
func personAt(t *testing.T, notAfter time.Time) (file, pass string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ca := caOf(t)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "admin", OrganizationalUnit: []string{"operator"}},
		NotBefore: time.Now().Add(-400 * 24 * time.Hour), NotAfter: notAfter, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	enc, err := identity.EncryptPerson("pw", identity.Person{Key: key, Cert: cert})
	require.NoError(t, err)
	dir := t.TempDir()
	file, pass = filepath.Join(dir, "p.person"), filepath.Join(dir, "pass")
	require.NoError(t, os.WriteFile(file, enc, 0o600))
	require.NoError(t, os.WriteFile(pass, []byte("pw\n"), 0o600))
	return file, pass
}

func TestACommandThatOpensAPersonFileWarnsInItsLastNinetyDays(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(caOf(t).cert)
	f := startFakeSigner(t, pool)
	revoke := func(file, pass string) string {
		text, _ := run(t, "operator", "revoke", "--admin", file, "--passphrase-file", pass, "--serial", "ab", "--socket", f.socket)
		return text
	}
	assert.NotContains(t, revoke(personAt(t, time.Now().Add(identity.PersonRenewWindow+time.Hour))), "warning", "control: before the window")
	text := revoke(personAt(t, time.Now().Add(identity.PersonRenewWindow-time.Hour)))
	assert.Contains(t, text, "warning")
	assert.Contains(t, text, "operator renew")
	assert.Contains(t, revoke(personAt(t, time.Now().Add(-time.Hour))), "ended", "and once it has ended")

	o := newFakeOrch(t)
	op := newOperator(t, o, "reader")
	file, pass := personAt(t, time.Now().Add(time.Hour))
	text, _ = run(t, "host", "list", "--orch-url", o.srv.URL, "--orch-ca", op.orchAuth, "--identity", file, "--passphrase-file", pass)
	assert.Contains(t, text, "operator renew", "a command through orch warns as well")
}

func TestOperatorRevoke_ByNameSendsTheNameSignedByTheAdmin(t *testing.T) {
	pool := x509.NewCertPool()
	pool.AddCert(caOf(t).cert)
	f := startFakeSigner(t, pool)
	admin, pass := adminFile(t, identity.RoleOperator, "pw")

	text, err := run(t, "operator", "revoke", "--admin", admin, "--passphrase-file", pass, "--name", "bob", "--socket", f.socket)
	require.NoError(t, err, text)
	var req identity.PersonRevokeRequest
	require.NoError(t, json.Unmarshal(f.got["/v1/revoke-person"], &req))
	assert.Equal(t, "bob", req.Name)
	assert.Contains(t, text, "every certificate of bob issued until 2026-11-28T03:00:00Z")

	_, err = run(t, "operator", "revoke", "--admin", admin, "--passphrase-file", pass, "--name", "bob", "--serial", "ab", "--socket", f.socket)
	assert.ErrorContains(t, err, "alternatives")
}
