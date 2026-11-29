# Rotate a host's key pair

Replace the pair one host reports to orch with through the signer and the host API, and revoke the old serial once the host holds the new pair. It ends a leaked or retired pair; it does not rotate an authority's key. The design is [ADR 0077](../architecture/adr/0077-the-signer-rotates-a-hosts-pair-with-the-old-serial-revoked-registers-offline-pairs-by-serial-and-hostd-refuses-a-revoked-key.md).

`<admin>` is root's or an operator's encrypted person file, and each command takes `--socket`, or `--host-ca` and `--endpoint`, as the other signer commands do ([first-hosts.md](./first-hosts.md)). `rotate-host` also calls the host's API as `<admin>`, at `--host`, and checks the host's certificate against `--host-ca`, so it takes `--host-ca` with `--socket` too. `TestFleet_RotatingARunningHostDeliversTheNewPairBeforeTheOldIsRevoked` and `TestFleet_RotatingAHostRevokesAnOfflinePairRegisteredBySerialAndTheHostServesTheNewPairAfterARestart` (`tooling/qemu/tests/rotate_fleet_test.go`) run steps 1 to 3.

## 0. Trust both host authorities

The pair a rotation delivers is issued by the signer's host authority. A host whose pair an earlier `naructl gen node` wrote offline serves a pair of another authority, the one `gen host-ca` wrote before naructl removed it. A deployment that rotates such a host through the signer gives the host's clients both authorities, or they refuse the new pair:

1. Read the signer's host authority with `naructl signer ca` (`GET /v1/ca`) and keep it as `<signer host ca>`.
2. Orch: put it beside the offline authority in one PEM file and give that file to `gen node --orch-host-ca` (`spec.orch.hostCA`). Orch trusts every certificate of the file for the hosts' pairs. `gen node` accepts a file of several certificates.
3. The operator: put both in one PEM file, `<host authorities>`, and give it to the rotation's `--host-ca` and to every other client of the host API.

Skip this for a host whose serving certificate the signer's host authority already issued, and give `--host-ca` the signer's host authority alone.

## 1. A pair an earlier `gen node` wrote: register its serial

A host whose certificate the signer issued is already known to it. A pair an earlier `gen node` wrote is issued offline from that authority, so the signer holds no record of it: register the certificate, from the user-data's `/run/naru-hostd/tls.crt` saved as `<tls.crt>`:

```
naructl signer register-host --admin <admin> --passphrase-file <passphrase file> --host-id <host ID> --cert <tls.crt>
```

It prints `naructl: registered serial <serial> for <host ID>; rotate-host revokes it`. The command refuses a certificate whose CN is not `--host-id`. A host the signer has no serial for is refused by the next step with a message that names this one.

The rotation replaces a registered serving pair too: the host serves the new pair at once, without a restart, and keeps it after one, though its seed still carries the old pair, because the host stores the pair beside `--host-key` (`serving.pem`) and serves that first.

## 2. Rotate

```
naructl signer rotate-host --admin <admin> --passphrase-file <passphrase file> --host-id <host ID> --host <host address> --host-ca <host authorities> --endpoint <control host>
```

`--host` is the host's address, an IP address with or without a port (`7443` when none is given). `--host-server-name` is the name the host's certificate is checked against in place of that address, which is `h-<id>` for a host that joined from the install seed ([first-hosts.md](./first-hosts.md)). The host must take `<admin>`'s certificate, as every host whose pool holds the signer's operator authority does. The command does four things in this order:

1. The signer issues a new certificate for a key made on this workstation and revokes nothing.
2. The host takes the pair through `PUT /v1/identity`. It reports to orch with it first, and stores and serves it only when orch accepts.
3. naructl checks that the serial the host reports with is the new one, and waits up to 30 seconds until the host API presents the new certificate on a new connection.
4. The signer revokes every other serial it holds for the host. The list reaches the peers within its TTL (30 seconds) and the other signers at the next sync.

It prints `naructl: rotated <host ID>: it reports to orch with the new pair, serial <serial>, valid until <time>, and its old serials are revoked`. The key is written nowhere but the host.

If it fails before step 4, the old pair is valid and in use, and the message says so; the new serial is revoked by the next rotation. If it fails at step 4, the host already reports with the new pair and the message says to run the command again.

## 3. Check it, and what a revoked key does

Check it with `naructl host list`: the host keeps reporting to orch, its `LastSeen` advancing, and a client that presents the old pair is refused once the list has reached orch.

`naru-hostd` chooses its serving pair at start: the stored `serving.pem` when it is not revoked, else the seed pair (`/run/naru-hostd/tls.crt`) when that is not revoked, else it logs `refusing to serve with a revoked key` with the file, the subject and the serial, and exits 1. It checks the pair it serves and the one beside `--host-key` every minute and exits the same way. Only `naru-hostd` stops: init and the Node API keep running.

If the host's data disk is wiped, the stored pair is lost and the seed pair applies again. When that is revoked the host does not start: install it again from the install seed, so that it joins and the signer issues its pair (`naructl gen node` writes no pair for a host). Destroy the old key.
