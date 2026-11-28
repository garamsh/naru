package signer

import (
	"crypto"
	"crypto/x509"
	"fmt"
	"slices"
	"time"

	"github.com/garamsh/naru/lib/identity"
)

// personRenewNonce is the prefix of the nonce a person's renewal from the certificate of serial
// spends; the thumbprint of the new key follows it (ADR 0124).
func personRenewNonce(serial string) string { return "renew-person:" + serial + ":" }

// RenewPerson issues a person, root, an operator, a reader or an automation, a further certificate
// for a request signed with its current one in the last identity.PersonRenewWindow of its life, for
// a new key the person made (ADR 0124). The new certificate has the current one's name and role and
// is valid a year.
//
// A certificate renews once, and its renewal revokes it: in one signing of the list the signer takes
// renew-person:<serial>:<the new key's thumbprint> as a nonce until the certificate would have
// expired, and puts the serial on the list, so a copy of the old file renews nothing and is refused
// everywhere the list reaches. A person whose answer was lost asks again with the same request: the
// nonce names its new key, so a request for that key is issued again though the certificate that
// signed it is revoked, and one for any other key is 403. A certificate revoked otherwise, or a
// person revoked by name, renews nothing.
func (s *Signer) RenewPerson(signed []byte) (identity.Issued, error) {
	a, err := s.ready()
	if err != nil {
		return identity.Issued{}, err
	}
	now := s.now()
	// The list is checked below, under the lock: a retry is signed by the certificate the renewal
	// revoked, so the serial counts only when no renewal of it was for this key.
	who, raw, err := identity.VerifyRequest(signed, identity.ActionRenewPerson, a.operatorPool(), nil, now)
	if err != nil {
		return identity.Issued{}, err
	}
	cert, err := identity.RequestCertificate(signed)
	if err != nil {
		return identity.Issued{}, err
	}
	if !identity.IsPersonRole(who.Role) || !namePattern.MatchString(who.Subject) {
		return identity.Issued{}, fmt.Errorf("%w: %s may not %s", ErrForbidden, who.Role, identity.ActionRenewPerson)
	}
	var req identity.PersonRenewal
	if err := decode(raw, &req); err != nil {
		return identity.Issued{}, err
	}
	if due := who.NotAfter.Add(-identity.PersonRenewWindow); now.Before(due) {
		return identity.Issued{}, fmt.Errorf("%w: renew from %s", identity.ErrPersonNotDue, due.Format(time.RFC3339))
	}
	csr, err := parseCSR(req.CSR)
	if err != nil {
		return identity.Issued{}, err
	}
	if k, ok := csr.PublicKey.(interface{ Equal(crypto.PublicKey) bool }); !ok || k.Equal(who.PublicKey) {
		return identity.Issued{}, fmt.Errorf("%w: a person renews for a new key, not the current certificate's", ErrBadRequest)
	}
	jkt, err := identity.KeyThumbprint(csr.PublicKey)
	if err != nil {
		return identity.Issued{}, fmt.Errorf("%w: %w", ErrBadRequest, err)
	}

	if renewHook != nil {
		renewHook()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.auth
	if err := s.checkSynced(now); err != nil {
		return identity.Issued{}, err
	}
	if err := cur.crl.CheckPerson(cert); err != nil {
		return identity.Issued{}, err
	}
	prefix := personRenewNonce(who.Serial)
	renewedFor, renewed := cur.crl.UsedPrefix(prefix, now)
	switch {
	case renewed && renewedFor != jkt:
		return identity.Issued{}, fmt.Errorf("%w: serial %s renewed for another key", ErrRenewed, who.Serial)
	case !renewed && cur.crl.Revokes(who.Serial):
		return identity.Issued{}, fmt.Errorf("%w: serial %s", identity.ErrRevoked, who.Serial)
	}
	issued, err := issueLeaf(cur.operator, now, who.Subject, who.Role, csr.PublicKey, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, nil)
	if err != nil {
		return identity.Issued{}, err
	}
	next := cur.withIssued(issued.Serial, who.Role)
	files := []stagedFile{{issuedFile, next.marshalIssued()}}
	if !renewed {
		crl := cur.successor(now)
		crl.Nonces[prefix+jkt] = who.NotAfter
		crl.Serials = slices.Sorted(slices.Values(append(crl.Serials, who.Serial)))
		if err := next.signCRL(crl); err != nil {
			return identity.Issued{}, err
		}
		files = append(files, stagedFile{crlFile, next.crlSigned})
	}
	if err := commitFiles(s.dir, files); err != nil {
		return identity.Issued{}, err
	}
	s.auth = next
	s.log.Info("renewed a person's certificate", "subject", who.Subject, "role", string(who.Role), "serial", issued.Serial,
		"previous_serial", who.Serial, "key_thumbprint", jkt, "again", renewed)
	return issued, nil
}

// RevokePerson revokes a person by name, for a request root or an operator signed: every
// certificate of a person of that name, root's, an operator's, a reader's or an automation's,
// issued until now by any signer, through the list's entry for the name (ADR 0124). A certificate
// issued after it is valid. Only root revokes root by name, as only root revokes a root serial.
func (s *Signer) RevokePerson(signed []byte) (identity.PersonRevocation, error) {
	var req identity.PersonRevokeRequest
	who, _, err := s.authorise(signed, identity.ActionRevokePerson, &req, identity.RoleRoot, identity.RoleOperator)
	if err != nil {
		return identity.PersonRevocation{}, err
	}
	if !namePattern.MatchString(req.Name) {
		return identity.PersonRevocation{}, fmt.Errorf("%w: name %q", ErrBadRequest, req.Name)
	}
	if req.Name == "root" && who.Role != identity.RoleRoot {
		return identity.PersonRevocation{}, fmt.Errorf("%w: only root revokes root", ErrForbidden)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, now := s.auth, s.now()
	crl := cur.successor(now)
	// The entry is the NotBefore of a certificate issued now, which the signer backdates, so the
	// list revokes exactly the certificates issued until now.
	at := now.Add(-notBeforeBackoff)
	crl.People = withName(crl.People, req.Name, at)
	next := *cur
	if err := next.signCRL(crl); err != nil {
		return identity.PersonRevocation{}, err
	}
	if err := commitFiles(s.dir, []stagedFile{{crlFile, next.crlSigned}}); err != nil {
		return identity.PersonRevocation{}, err
	}
	s.auth = &next
	s.log.Info("revoked a person by name", "subject", req.Name, "revoked_at", at, "seq", crl.Seq,
		"revoked_by", who.Subject, "revoked_by_serial", who.Serial)
	return identity.PersonRevocation{Name: req.Name, RevokedAt: next.crl.People[req.Name]}, nil
}

// withName returns names, a list's entries by name, with name revoked at at, keeping a later
// revocation already there.
func withName(names map[string]time.Time, name string, at time.Time) map[string]time.Time {
	if names == nil {
		names = map[string]time.Time{}
	}
	if cur, ok := names[name]; !ok || at.After(cur) {
		names[name] = at
	}
	return names
}
