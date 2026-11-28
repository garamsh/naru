# ADR 0124: a person renews its certificate for a new key in its last 90 days, the renewal revokes the old one, a person is revoked by name, and a person's authority files trust the authority by its key, superseding ADR 0121 in part

> Status: accepted
> Date: 2026-11-28

Append-only: once merged, the body below is not rewritten. A fact later found wrong is corrected in an appended note, not edited out; a revised decision is a new ADR that supersedes this one.

Drafted for garamsh/naru#412, as part (d) of the six pull requests in the PM's decision 2 that [ADR 0121](./0121-the-signer-makes-and-holds-its-authorities-signs-each-again-under-its-key-two-years-before-it-ends-and-an-enrollment-key-enrolls-one-host-within-a-day-superseding-adr-0040-in-part.md)'s context records. It builds ADR 0121 item 7's "Root and each operator renew theirs from their own device", for every person role, and item 4's refresh of the people's files. It supersedes in part ADR 0121 item 4, "A holder of a pool takes the authorities' certificates from `GET /v1/ca` and adds them to its pool", for the people's files: a person's file is not added to, and it trusts the authority by its subject and key (item 6).

It extends [ADR 0116](./0116-a-caller-registers-once-with-a-one-time-token-root-asks-the-signer-for-and-a-key-it-makes-where-it-runs-and-renews-its-own-certificate-superseding-adr-0108-item-4s-issuance.md)'s renewal for a new key and its revocation by name to people, in an entry of the list of their own. ADR 0116's `callers` entry is not changed, and the rest of ADR 0121 stands. Neither body is edited.

## Context

- **A person is root, an operator, a reader or an automation** (`identity.IsPersonRole`). The signer issues each a certificate under the operator authority for a year, and the person keeps it with its key in an encrypted person file. Until this record, only root renewed one, by issuing a new one (`naructl operator add`), and root's own was renewed only by the recovery key.
- **A person's key lives on the person's device.** Nothing is derived from it and nothing else holds it, so a renewal can be for a new key, which a stolen copy of the old file does not have.
- **A person reaches orch, the signer, or both.** Most operators reach only orch's API. One on the control host reaches the signer's socket, or the signer through a Node's API.
- **A person's authority files are PEM certificates of an authority:** `--orch-ca` for orch, and `--host-ca` for a host. After the signer signs the authority again under its key (ADR 0121 item 3), the file's certificate still verifies until it ends, and then every command that uses it fails. Orch presents its leaf and its authority's latest certificate (ADR 0123 item 3); a host presented its leaf alone.
- **A serial revocation reaches only certificates some signer recorded.** A renewal is recorded where it was issued. Root revoked by serial at reissue-root only the root serials of the signer that took the request.
- **The PM's decisions on the design (2026-11-28).** The design was approved with these answers:
  - (i) the renewal revokes the old certificate, in the same signing of the list as the renewal's nonce, so a stolen old file does not keep working for up to 90 days after the holder renewed. The nonce names the new key's thumbprint, so a lost answer is recovered by asking again for the same key; another key is refused. Both cases are tested;
  - (ii) an explicit renew, and a warning from every command that opens a person file in its window;
  - (iii) the window is 90 days;
  - (iv) people are revoked by name through an entry of the list, not a per-signer registry, and a verifier older than this release, which ignores the entry, is named in the release notes.

## Decision

1. **A person renews its certificate for a new key.**
   - The person makes a new key on its device and signs `renew-person` (`identity.ActionRenewPerson`) with its current key and certificate. The body (`identity.PersonRenewal`) is a certificate request for the new key.
   - The signer's `POST /v1/person-renew` verifies the request against the operator authority and requires a person role. A request for the current certificate's key is 400.
   - The new certificate has the current one's CN and role, client authentication only, and lives a year. Its serial is recorded with the role in `issued.json`.
2. **The window is the last 90 days.** `identity.PersonRenewWindow` is 90 days. A renewal earlier than that is 409 (`identity.ErrPersonNotDue`). A certificate that has ended renews nothing: root issues the person a new one, and the recovery key reissues root.
3. **The renewal revokes the certificate it renewed, and a lost answer is asked for again.**
   - In one signing of the list the signer takes the nonce `renew-person:<serial>:<thumbprint>` until the old certificate would have ended, and puts the old serial on the list. The thumbprint is the unpadded base64url SHA-256 of the new key's SubjectPublicKeyInfo (`identity.KeyThumbprint`).
   - A request signed by a certificate whose nonce names the same key is answered again with a further certificate for that key, though the certificate that signed it is revoked. One for another key is 403, as is one from a certificate revoked otherwise.
   - The list is checked under the lock every revocation and renewal takes, so a revocation that lands between the verification and the issue ends the renewal.
   - Orch's sync carries the nonce and the serial to every signer, so a copy of the old file renews nothing anywhere the list reaches.
4. **Root or an operator revokes a person by name.**
   - `POST /v1/revoke-person` (root or an operator; body the name) sets the list's `people` entry for the name to the NotBefore a certificate issued then has, which the signer backdates a minute. Every person certificate of that name issued until then, by any signer, is refused by `identity.Authenticate`: at the signer, orch's API, hostd and the Node API. A certificate issued after it is valid.
   - Only root revokes root by name, as only root revokes a root serial.
   - Orch's sync carries the entry, and of two times for one name the later stands.
   - `naructl operator revoke --name` sends it.
5. **Reissuing root revokes root by name.** `POST /v1/reissue-root` also sets `people["root"]` to a second before the NotBefore of the root it issues, so a root renewal another signer issued, which this signer holds no serial of, is refused too. A later entry already there stands.
6. **A person's authority files trust the authority by its subject and key.**
   - A connection's roots are the file's certificates and every certificate the server presents that re-signs one of them under its own key, by the rule hostd and orch already share (`identity.Resigns`). The chain is verified with the leaf naming the server (`identity.KeyPinnedTLS`). A certificate of the authority's name under another key, or of its key signed by another, is never a root.
   - naructl uses it for `--orch-ca`, the console among the commands, and for every host or Node API client file, a person file's `--host-ca` among them.
   - The host API presents its leaf followed by the certificate of `--client-ca` and its store that signed the leaf and ends last.
   - So a person's files outlive a re-signing with no edit. Nothing is added to them.
7. **naructl renews a person file and warns of one due.**
   - `naructl operator renew --identity <file> --passphrase-file <file>` goes through orch (`--orch-url` with `--orch-ca`) or to the signer (`--socket`, or `--config` with `--endpoint`).
   - Before it asks, it keeps the new key, with the certificate it renews, encrypted under the same passphrase in `<file>.renewing`. A run that finds one for the file's certificate asks for that key again, so a run whose answer was lost asks for the same key.
   - It checks the answer is for the new key under the person's name, replaces the file whole by a rename, mode 0600, under the same passphrase, and then removes `<file>.renewing`. Until the rename the old file stands.
   - Every command that opens a person file in its last 90 days warns that it is due and names `operator renew`, and one whose certificate has ended says root issues a new one.
8. **Orch passes on a person's renewal.** Orch's `POST /v1/people/renew` takes a renewal a person signed with the certificate it connects with, byte for byte, as `POST /v1/hosts/renew` takes a host's (ADR 0122), and passes it to its signer. Orch reads nothing else of it; the signer verifies it.

## Options considered

- **The old certificate stays valid beside the new until it ends,** as a caller's does (ADR 0116). Rejected by the PM: a stolen old file would keep working for up to 90 days after the holder renewed.
- **Revoke the old certificate at renewal with a plain once-nonce.** Rejected: a person whose answer was lost would hold only a revoked file and need root. The thumbprint in the nonce lets the same request be answered again, and only for the key it named.
- **Renew under the same key,** as a host and an orch member do. Rejected: nothing is derived from a person's key, the key never leaves the device, and a stolen old file could then renew as often as the holder.
- **Renew silently inside other commands.** Rejected: a person file can sit on read-only or removable media, and a secret file should not be rewritten as a side effect.
- **A per-signer registry of people's serials,** as `orchs.json` is for orch members. Rejected: a renewal at another signer would be missed, which is what ADR 0123 item 5 has to work around. The list's entry reaches every signer and verifier.
- **Store re-signings beside a person's file,** as hostd and orch keep a store. Rejected: a person's files are copied between devices and held read-only, and a store would be one more file per device to keep. The server presents the re-signing in every handshake.
- **Orch takes a revoked serial for the renewal route,** so a lost answer is asked for again through orch after orch's list has the revocation. Rejected: orch's authentication would then have a route a revoked certificate reaches.

## Consequences

- Root, operators, readers and automations renew their own certificates in the last 90 days, from their own devices, and the old certificate stops working when the renewal lands.
- **A lost answer through orch is asked for again only until orch's list has the revocation.** Orch refuses the revoked certificate on its own API from then on. The person then asks the signer, which a person who reaches only orch cannot, and root issues a new certificate instead.
- **A verifier older than this release ignores the `people` entry.** A person revoked by name stays valid there until it is upgraded. The release notes say so.
- **A person revoked by name and issued again keeps the entry.** The name's new certificates are valid, because they are issued after it.
- The signer gains `POST /v1/person-renew` and `POST /v1/revoke-person`, orch `POST /v1/people/renew`, and naructl `operator renew` and `operator revoke --name`. `lib/identity`'s list gains `people`, and the package gains `KeyThumbprint`, `KeyPinnedTLS` and `UsedPrefix`.

## Signs the decision was wrong

- People lose renewal answers through orch often enough that root's re-issue is routine: orch should pass a retry on.
- Persons ignore the warning until their certificates end: the renewal should be automatic where the file is writable.
- A person revoked by name keeps working at a verifier older than this release, and the operator did not know: the release note is not enough.
