# Nextcloud → RaidPilot migration helper private lab 0.2
Adds authenticated admin review **only for unresolved ordinary-file content conflicts**. The v0.1 source and tests remain unchanged; use review_migration.py as the v0.2 entry point. No actual RaidPilot/Nextcloud or S71 shares accessed; live migration is disabled. See README.md for architecture, official API references, and production gates.

## Run the complete lab
On isolated Linux with Python 3.12+ and /tmp mounted as tmpfs:

    PYTHONDONTWRITEBYTECODE=1 python -m unittest -v test_migration.py test_review_migration.py

The tests create synthetic loopback WebDAV servers, independent temporary admin state and staging directories, and exercise the actual CLI. No dependencies or network download. Use only fixture credentials, not real passwords.

## Manual fixture workflow
Create separate private staging and admin directories:

    mkdir -m 700 /tmp/rp-import-data /tmp/rp-import-admin
    python review_migration.py init-admin --fixture --admin-state /tmp/rp-import-admin

Choose a fixture-only admin passphrase of at least 12 characters (prompted locally, hashed with PBKDF2). Then obtain preview from your synthetic loopback fixture server (replace PORT):

    python review_migration.py preview --fixture --admin-state /tmp/rp-import-admin --source http://127.0.0.1:PORT --user alice --scope chosen --destination /tmp/rp-import-data --limit-bytes 10000 --quota-bytes 10000 --reserve-bytes 1048576

The output lists aggregate counts and opaque conflict IDs, sizes and a deterministic suggested alternate filename suffix. Identical content is automatically verified/skipped; different content stays pending. Unknown tenant/authentication, unsafe paths, shared/external storage, size/quota/reserve, checksum or type problems stop the run rather than becoming reviewable conflicts.

Use the same parameters and exact preview token with mode review, plus:

    --confirm TOKEN --conflict-id ID --decision skip

This requires the separate fixture admin passphrase and source fixture credentials. Choices:
- skip: preserve existing RaidPilot data and leave the incoming file on Nextcloud.
- keep-both: write under the suggested collision-checked name in the same selected user's folder; also supply --accept-suffix exactly as shown. Original remains unchanged. If a safe alternate is unavailable, no keep-both option.
- defer: leave unresolved; no file changes for that item. Copy can complete other selected actions but exits with status 3 when items remain deferred.

Review only records an authenticated decision; it performs no copy. Commit via mode copy with the same parameters and --confirm TOKEN only after review. Unreviewed conflicts prevent commit. A changed source or destination creates a new conflict fingerprint or invalidates preview; a new decision is required. Existing matching bytes are reverified and skipped. The keep-both name is stable across interruptions. Atomic hard-link publication with no replacement applies to the isolated POSIX fixture only.

The local signed, chained audit ledger records opaque job/conflict IDs, choice, suffix, logical fixture-admin identity and UTC decision time without credentials, actual filenames, file contents or cross-tenant records. HMAC detects modified/reordered records, but it is not a tamper-proof production audit authority (the same operating-system owner holds the local fixture key and can truncate/remove the ledger). A shared/exclusive advisory lock prevents concurrent fixture-admin decision edits during copy. This is only a CLI simulation of authorization, not an actual RaidPilot admin-role security boundary.

## Required RaidPilot production integration
Map each migration job to a specific authenticated RaidPilot person ID and already validated storage root. The admin conflict view should be scoped to that job and delegated authority; a normal user cannot decide admin-only items; the admin cannot bypass tenant isolation or access unrelated folders. Server-side authorization, exclusive capacity/quota reservations, transaction-level version rechecks and append-only protected audit storage must be implemented and proven against synthetic multi-user fixtures before enabling live integration. Do not use the user's S71 SMB shares or alternate paths. No actual Nextcloud or RaidPilot calls, data movement, deletion, overwrite, deployment or publication performed. Source versions/trash/shares/calendar/contacts and ACL migration remain unsupported.

Neither this candidate nor its earlier v0.1 version grants production approval. Never enable real migration while target capacity is critically low or if per-user storage isolation is not verified. Destructive replacement is deliberately not offered because the live destination's backup/rollback protocol has not been proven.
