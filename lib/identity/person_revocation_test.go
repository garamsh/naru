package identity_test

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/garamsh/naru/lib/identity"
)

func TestAuthenticate_APersonRevokedByNameIsRefusedForEveryCertificateIssuedBeforeTheRevocation(t *testing.T) {
	c := newCA(t)
	for _, role := range []string{"root", "operator", "reader", "automation"} {
		cert, _ := c.issue(t, "alice", 0xab, now.Add(time.Hour), role) // NotBefore now-1h
		chains := [][]*x509.Certificate{{cert, c.cert}}
		_, err := identity.Authenticate(chains, &identity.CRL{People: map[string]time.Time{"alice": now}})
		assert.ErrorIs(t, err, identity.ErrRevoked, "%s issued before the revocation", role)
		_, err = identity.Authenticate(chains, &identity.CRL{People: map[string]time.Time{"alice": cert.NotBefore}})
		assert.ErrorIs(t, err, identity.ErrRevoked, "%s issued at the revocation", role)
		_, err = identity.Authenticate(chains, &identity.CRL{People: map[string]time.Time{"alice": cert.NotBefore.Add(-time.Second)}})
		assert.NoError(t, err, "control: %s issued after the revocation", role)
		_, err = identity.Authenticate(chains, &identity.CRL{Callers: map[string]time.Time{"alice": now}})
		assert.NoError(t, err, "control: a caller's revocation of the name revokes no %s", role)
	}
	for _, role := range []string{"caller", "host", "orch"} {
		cert, _ := c.issue(t, "alice", 0xac, now.Add(time.Hour), role)
		_, err := identity.Authenticate([][]*x509.Certificate{{cert, c.cert}}, &identity.CRL{People: map[string]time.Time{"alice": now}})
		assert.NoError(t, err, "a person's name revokes no %s certificate", role)
	}
}

func TestUsedPrefix_GivesTheRestOfALiveNonceThatStartsWithThePrefix(t *testing.T) {
	crl := &identity.CRL{Nonces: map[string]time.Time{"renew-person:ab:k1": now.Add(time.Hour), "renew-person:cd:k2": now.Add(-time.Hour)}}
	rest, ok := crl.UsedPrefix("renew-person:ab:", now)
	require.True(t, ok)
	assert.Equal(t, "k1", rest)
	_, ok = crl.UsedPrefix("renew-person:cd:", now)
	assert.False(t, ok, "an expired nonce is not taken")
	_, ok = crl.UsedPrefix("renew-person:ef:", now)
	assert.False(t, ok)
	_, ok = (*identity.CRL)(nil).UsedPrefix("renew-person:ab:", now)
	assert.False(t, ok)
}

func TestKeyThumbprintIsTheKeysAndNoOther(t *testing.T) {
	c := newCA(t)
	a, ak := c.issue(t, "a", 1, now.Add(time.Hour))
	_, bk := c.issue(t, "b", 2, now.Add(time.Hour))
	ta, err := identity.KeyThumbprint(a.PublicKey)
	require.NoError(t, err)
	tak, err := identity.KeyThumbprint(&ak.PublicKey)
	require.NoError(t, err)
	tb, err := identity.KeyThumbprint(&bk.PublicKey)
	require.NoError(t, err)
	assert.Equal(t, ta, tak)
	assert.NotEqual(t, ta, tb)
	sum := sha256.Sum256(a.RawSubjectPublicKeyInfo)
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(sum[:]), ta, "the digest of the certificate's own SubjectPublicKeyInfo")
	assert.NotContains(t, ta, ":", "it is safe inside a nonce")
	assert.Len(t, ta, 43)
}
