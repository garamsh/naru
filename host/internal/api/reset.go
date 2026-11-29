package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/garamsh/naru/lib/atomicfile"
	"github.com/garamsh/naru/lib/hostapi"
	"github.com/garamsh/naru/lib/identity"
)

// resetCheckTimeout bounds reading the revocation list for the revoked-pair check.
const resetCheckTimeout = 30 * time.Second

// MaintenanceInfo is what a host in maintenance mode reports at GET /v1/maintenance.
type MaintenanceInfo struct {
	HostID string
	Reason string
}

// MaintenanceHandler returns the routes of a host in maintenance mode (ADR 0082): the maintenance
// report and the reset, behind the same middleware as Handler. Nothing else is served, as no
// runtime is behind it.
func (s *Server) MaintenanceHandler(info MaintenanceInfo) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/maintenance", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, hostapi.Maintenance{HostID: info.HostID, Reason: info.Reason})
	})
	s.routeReset(mux)
	return s.recovering(s.logged(s.authorised(mux)))
}

// routeReset registers the reset call.
func (s *Server) routeReset(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/reset", s.reset)
}

// SignerNode is what a reset knows of the signer a host runs, whose authorities are on the data
// disk (ADR 0129). Scope all of such a host is refused, and scope data unless the host's
// configuration holds a restore authorisation that names the signer's Node and has not expired, as
// the reset clears the signer's directory and the host comes back only by restoring it (ADR 0127).
type SignerNode struct {
	// Name is the Node's metadata.name, which the signer restores for and a restore authorisation
	// names; it is not the host ID a reset is confirmed with.
	Name string
	// Unknown is why it cannot be told whether the host runs a signer, which refuses scopes data
	// and all; "" when it can.
	Unknown string
	// Restore returns the host ID spec.signer.restore's authorisation names and when it expires, or
	// an error when the configuration holds none or it cannot be read. Nil is a configuration that
	// holds none.
	Restore func() (hostID string, expiresAt time.Time, err error)
}

// resetMarker is the file hostd leaves for init, which reads it first after it mounts the data disk.
type resetMarker struct {
	Scope string `json:"scope"`
}

// reset records a reset of the data disk by scope and reboots the host, which carries it out at its
// next boot (ADR 0082). The confirmation must be the host's ID. Scope all is refused with 409 while
// the pair the configuration names is revoked, as it blanks the stored serving pair with the rest
// of the disk, so the host would serve the configuration's pair after the reboot and be
// unreachable. Scope data keeps the stored pair (ADR 0129), so the host serves after it the pair it
// serves now.
func (s *Server) reset(w http.ResponseWriter, r *http.Request) {
	var req hostapi.ResetRequest
	if !decode(w, r, &req) {
		return
	}
	switch req.Scope {
	case hostapi.ResetStore, hostapi.ResetData, hostapi.ResetAll:
	default:
		invalid(w, "scope")
		return
	}
	if s.deps.HostID == "" || s.deps.ResetMarker == "" || s.deps.Reboot == nil {
		writeJSON(w, http.StatusNotImplemented, hostapi.ErrorBody{Error: "this host was started without a reset"})
		return
	}
	if req.Confirm != s.deps.HostID {
		invalid(w, "confirm")
		return
	}
	if msg, code := s.signerRefusal(req.Scope); msg != "" {
		writeJSON(w, http.StatusConflict, hostapi.ErrorBody{Error: msg, Code: code})
		return
	}
	if req.Scope == hostapi.ResetAll {
		if msg := s.revokedPair(r.Context()); msg != "" {
			writeJSON(w, http.StatusConflict, hostapi.ErrorBody{Error: msg, Code: hostapi.CodeRevokedPair})
			return
		}
	}
	b, _ := json.Marshal(resetMarker{Scope: req.Scope})
	if err := atomicfile.Write(s.deps.ResetMarker, b, 0o600); err != nil {
		s.deps.Log.Error("cannot record the reset", "file", s.deps.ResetMarker, "err", err.Error())
		writeJSON(w, http.StatusInternalServerError, hostapi.ErrorBody{Error: "the reset cannot be recorded"})
		return
	}
	s.deps.Log.Warn("reset requested; the host reboots", "scope", req.Scope)
	writeJSON(w, http.StatusAccepted, hostapi.ResetResponse{Scope: req.Scope})
	go func() {
		// The answer is on its way; the reboot ends this process, so give it a moment to be sent.
		time.Sleep(time.Second)
		if err := s.deps.Reboot(); err != nil {
			s.deps.Log.Error("cannot reboot for the reset", "err", err.Error())
			_ = os.Remove(s.deps.ResetMarker)
		}
	}()
}

// signerRefusal returns why a reset of scope is refused on a host that runs the signer, or may, and
// the Code it is refused with; "" when it is not (ADR 0129).
func (s *Server) signerRefusal(scope string) (msg, code string) {
	n := s.deps.Signer
	if n == nil || scope == hostapi.ResetStore {
		return "", ""
	}
	if n.Unknown != "" {
		return "whether this host runs the signer cannot be told, so a reset of scope " + scope + " is refused and scope store is not: " + n.Unknown, hostapi.CodeSignerHost
	}
	if scope == hostapi.ResetAll {
		return "this host runs the signer, whose authorities are on its data disk, so a reset of scope all is refused: re-install the host from the release disks (docs/operate/recover-the-control-plane.md)", hostapi.CodeSignerHost
	}
	const why = "this host runs the signer and a reset of scope data clears the signer's directory, so it is refused unless spec.signer.restore holds root's restore authorisation for this Node's metadata.name (ADR 0127), with which the host restores the signer at its next boot: "
	if n.Restore == nil {
		return why + "the configuration has no spec.signer.restore", hostapi.CodeSignerRestore
	}
	id, expiresAt, err := n.Restore()
	switch {
	case err != nil:
		return why + "spec.signer.restore.authorisation cannot be read: " + err.Error(), hostapi.CodeSignerRestore
	case id != n.Name:
		return why + fmt.Sprintf("the authorisation is for host %q, not this Node's metadata.name %q", id, n.Name), hostapi.CodeSignerRestore
	case !s.now().Before(expiresAt):
		return why + "the authorisation expired at " + expiresAt.UTC().Format(time.RFC3339) + "; sign another with naructl signer restore", hostapi.CodeSignerRestore
	}
	return "", ""
}

// revokedPair returns why the pair the configuration names cannot serve, or "" when it can, or
// when no pair or list is configured to check. A list that cannot be had refuses the reset: the
// check cannot be answered.
func (s *Server) revokedPair(ctx context.Context) string {
	if s.deps.CheckPair == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, resetCheckTimeout)
	defer cancel()
	if err := s.deps.CheckPair(ctx); err != nil {
		return "the pair that would serve after a reset is revoked or cannot be checked, and the host would be unreachable: " + err.Error()
	}
	return ""
}

// ServerTLS returns the configuration of a listener that serves pair, requires a client certificate
// that chains to pool and, when revocations is not nil, refuses a revoked one at the handshake.
func ServerTLS(get func(*tls.ClientHelloInfo) (*tls.Certificate, error), pool *x509.CertPool, revocations *identity.RevocationList) *tls.Config {
	conf := &tls.Config{
		MinVersion: tls.VersionTLS13, GetCertificate: get,
		ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, NextProtos: []string{"http/1.1"},
	}
	if revocations != nil {
		conf.VerifyConnection = revocations.VerifyConnection
	}
	return conf
}
