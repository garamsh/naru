package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/garamsh/naru/lib/identity"
)

// signedRequest writes a request signed by a throwaway key to a file and returns its path.
func signedRequest(t *testing.T, action string, body any, expiresAt time.Time) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "root"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	data, err := identity.SignRequest(action, body, expiresAt, key, cert)
	require.NoError(t, err)
	file := filepath.Join(t.TempDir(), "restore.authorisation")
	require.NoError(t, os.WriteFile(file, data, 0o600))
	return file
}

func TestReadRestore_IsTheHostAndExpiryTheAuthorisationNames(t *testing.T) {
	exp := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	file := signedRequest(t, identity.ActionRestore, identity.RestoreRequest{
		BundleSHA256: strings.Repeat("0", 64), HostID: "control-1", Nonce: strings.Repeat("ab", identity.NonceBytes), NotBefore: exp.Add(-time.Hour),
	}, exp)
	id, expiresAt, err := readRestore(file)
	require.NoError(t, err)
	assert.Equal(t, "control-1", id)
	assert.True(t, expiresAt.Equal(exp), "the expiry is the request's: %s", expiresAt)
}

func TestReadRestore_RefusesARequestForAnotherAction(t *testing.T) {
	file := signedRequest(t, "rotate", identity.RestoreRequest{HostID: "control-1"}, time.Now().Add(time.Hour))
	_, _, err := readRestore(file)
	require.Error(t, err)
	assert.Contains(t, err.Error(), identity.ActionRestore)
}

func TestReadRestore_RefusesAFileThatIsNoSignedRequest(t *testing.T) {
	file := filepath.Join(t.TempDir(), "restore.authorisation")
	require.NoError(t, os.WriteFile(file, []byte("not a request"), 0o600))
	_, _, err := readRestore(file)
	require.Error(t, err)
	_, _, err = readRestore(filepath.Join(t.TempDir(), "absent"))
	require.Error(t, err)
}

func TestSignerNode_IsNilOnlyOnAHostThatTellsItRunsNone(t *testing.T) {
	assert.Nil(t, signerNode("", "", ""), "a host that runs no signer")
	n := signerNode("naru-control-1", "", "")
	require.NotNil(t, n)
	assert.Equal(t, "naru-control-1", n.Name, "the name a restore authorisation names")
	assert.Nil(t, n.Restore, "a signer host whose configuration holds no restore")
	n = signerNode("", "", "the seed cannot be read")
	require.NotNil(t, n, "a host that cannot tell")
	assert.Equal(t, "the seed cannot be read", n.Unknown)
	exp := time.Now().Add(time.Hour).Truncate(time.Second)
	file := signedRequest(t, identity.ActionRestore, identity.RestoreRequest{HostID: "control-1"}, exp)
	n = signerNode("naru-control-1", file, "")
	require.NotNil(t, n.Restore)
	id, expiresAt, err := n.Restore()
	require.NoError(t, err)
	assert.Equal(t, "control-1", id)
	assert.True(t, expiresAt.Equal(exp))
}
