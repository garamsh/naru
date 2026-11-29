package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/garamsh/naru/host/internal/api"
	"github.com/garamsh/naru/lib/identity"
)

// signerNode is what a reset knows of the signer the host runs, from the flags init writes (ADR
// 0129): the Node's metadata.name when it runs one, the file of spec.signer.restore's
// authorisation and, in maintenance mode, why init could not tell. It is nil on a host that runs
// none.
func signerNode(name, restoreFile, unknown string) *api.SignerNode {
	if name == "" && unknown == "" {
		return nil
	}
	n := &api.SignerNode{Name: name, Unknown: unknown}
	if restoreFile != "" {
		n.Restore = func() (string, time.Time, error) { return readRestore(restoreFile) }
	}
	return n
}

// readRestore returns the host ID that the restore authorisation in file names and when it
// expires. It does not verify the signature: the signer does when it restores, and a reset only
// asks whether the host would restore it at its next boot.
func readRestore(file string) (string, time.Time, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", time.Time{}, err
	}
	action, body, err := identity.ReadRequest(data)
	if err != nil {
		return "", time.Time{}, err
	}
	if action != identity.ActionRestore {
		return "", time.Time{}, fmt.Errorf("it is a request to %s, not to %s", action, identity.ActionRestore)
	}
	var req identity.RestoreRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return "", time.Time{}, fmt.Errorf("its body is not a restore request: %w", err)
	}
	expiresAt, err := identity.RequestExpiry(data)
	if err != nil {
		return "", time.Time{}, err
	}
	return req.HostID, expiresAt, nil
}
