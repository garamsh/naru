# ADR 0127: a blank signer restores itself at its start from spec.signer.restore, for root's offline request bound to the bundle, the host, a day and one use, superseding ADR 0040 in part

> Status: accepted
> Date: 2026-11-29

Append-only: once merged, the body below is not rewritten. A fact later found wrong is corrected in an appended note, not edited out; a revised decision is a new ADR that supersedes this one.

Drafted for garamsh/naru#412, as part (f2b) of the work [ADR 0125](./0125-a-signer-issues-its-own-node-a-host-certificate-which-the-node-api-and-hostd-serve-and-the-apis-trust-the-signers-operator-and-orch-authorities-so-no-person-makes-their-authorities-superseding-adr-0017-and-0121-in-part.md) records. [ADR 0126](./0126-naru-signer-init-prints-the-host-authority-a-joined-hosts-node-api-trusts-the-re-signings-hostd-keeps-and-the-signer-commands-reach-a-nodes-api-as-their-person.md) left the restore of a blank control host's signer to this one. It supersedes [ADR 0040](./0040-naru-signer-alone-holds-the-authority-keys-in-a-private-directory-and-issues-certificates-over-a-unix-socket-against-signed-requests-and-a-recovery-key-opens-the-bundle-that-restores-them.md) item 9, and item 4 where it lists `POST /v1/restore`.

## Context

- **A blank signer cannot be reached through its Node.** On the signer path a control host's Node API serves the certificate its own signer issued (ADR 0125 item 5). A blank signer has issued none, so the Node API refuses every handshake, and `naructl signer restore --host-ca --endpoint` never reaches `POST /v1/restore` (ADR 0126, Consequences). What is left is `--socket`, which needs a shell on the host, and `--config`, whose client file is the person-made authority that ADR 0125 removes.
- **The user-data already carries the recovery files.** `docs/operate/recover-the-control-plane.md` step 2 places the recovery key and its passphrase on the first host as `spec.files` owned by the signer's user, and names that risk. The restore reads them on the host by path.
- **Root's restore request bound only the bundle.** It named the bundle's SHA-256 and expired two minutes after naructl signed it. A request that rides in user-data is signed before the host boots, and is readable on the host until the user-data is replaced.
- **The PM's decision (2026-11-29).** The signer restores itself at start from user-data, under this ADR, in (f2b) beside the fleet restore test. Root's offline-signed restore request must be bound to the bundle's SHA-256, to the target host ID, to a short expiry of 24 hours at most, and to single use, recorded so it cannot replay. A request that fails any check restores nothing and logs why. Trust on first use is rejected.

## Decision

1. **`spec.signer.restore` restores a blank signer before it serves.**
   - The section holds the sealed bundle as base64 text (`bundle`), root's signed request (`authorisation`), and the absolute paths on the Node of the recovery key file (`recoveryKey`) and of its passphrase file (`passphraseFile`). It excludes `bootstrap` and `replica`.
   - init writes the bundle and the request under `/run/naru-signer` and runs `naru-signer restore --host-id=<metadata.name>` as a setup step of the signer's service, while the directory has no `recovery-public.json`, as it runs `init` and `join`. `serve` then starts with every listener.
   - `gen node` writes the section from `--signer-restore-bundle`, `--signer-restore-authorisation`, `--signer-restore-recovery-key` and `--signer-restore-passphrase-file`, all four or none.
2. **Root's restore request is bound to the bundle, the host, a day and one use.**
   - The body names the bundle's SHA-256, the host ID and a nonce of 16 random bytes in hex.
   - The signer refuses a request that root did not sign under the bundle's own authorities, as before. It also refuses one that names another bundle or another host ID than the one init gives it, one that has expired, one that has more than 24 hours left when the signer reads it (`identity.MaxRestoreTTL`), and one without a nonce of the usual length.
   - **Single use.** A restore signs the request's nonce into the restored authorities' revocation list until the request expires. That list is the one the signer already keeps spent nonces in ([ADR 0052](./0052-a-reissue-nonce-is-signed-into-the-revocation-list-so-orchs-sync-carries-it-to-every-signer-and-a-peered-signer-refuses-a-reissue-until-it-has-taken-the-list-lately.md)), and orch's sync carries it to every other signer. The signer refuses a request whose nonce the bundle's list already holds.
   - `naructl signer restore` signs the request offline: `--bundle`, `--host-id`, `--ttl` (one hour by default, refused above 24 hours) and `--out`. It reaches no signer.
3. **A refused restore restores nothing and says why.** Every check runs before the signer writes. `naru-signer restore` exits non-zero with `restored nothing:` and the reason, which the console and the service's log show, and the directory stays blank. A successful one logs the bundle's SHA-256, the host ID and the nonce.
4. **`POST /v1/restore` is gone.** A restore runs only at start from the user-data, the one place the host ID comes from init, so there is one request form and one path. A blank signer serves its socket alone, which answers every call that it holds no authorities, and no longer waits to be filled while serving.

## Options considered

- **Trust on first use**: the blank signer takes the first bundle it is given. Rejected by the PM: whoever reaches the host first chooses its authorities.
- **Keep `POST /v1/restore` beside the start path.** Rejected: the socket path has no host ID unless the signer is given one, and two paths need two forms of the request.
- **A restored list in the signer's directory.** Rejected: the directory is what the loss blanks, so a list there is empty exactly when a replay could happen. The revocation list leaves the host through orch's sync.
- **Carry the recovery key and its passphrase in `spec.signer.restore`.** Rejected: init would write secrets that `GET /v1/config` would then have to redact; the runbook's `spec.files` already places them, owned by the signer's user.
- **Accept the 24-hour bound with a margin for clock skew.** Rejected: the PM's bound is 24 hours at most. naructl refuses a longer `--ttl`, so only a request signed for 24 hours on a clock ahead of the signer's is refused.

## Consequences

- A blank control host's signer is restored by booting it with the bundle and root's request in its user-data. No person reaches its Node first, so `docs/operate/recover-the-control-plane.md` step 3 becomes part of step 2.
- **The remaining replay.** The nonce is spent in the restored list, not in the bundle. A second loss of the same host within the request's life, before orch has synced the list to another signer, boots from the same user-data. It restores the same bundle on the same host, which is what root signed. The user-data of the next step leaves the restore section out, as it leaves out the recovery files.
- A request older than its `--ttl` is refused at boot, and root signs another. The fleet test signs it just before the boot.
- `tooling/qemu`'s fleet restore test boots the first control host with `spec.signer.restore` in place of calling `naructl signer restore --config`.

## Signs the decision was wrong

- Operators sign requests for 24 hours as a habit and boots fail on skew: then the bound needs a margin, or naructl's default and its maximum should differ.
- A restored host is lost again within a day and the second boot needs a fresh request anyway: then the nonce should also be kept on the data disk outside the signer's directory.
- A deployment needs to restore a signer whose host it cannot reboot: then a restore through the socket is needed again, with the host ID given to `serve`.
