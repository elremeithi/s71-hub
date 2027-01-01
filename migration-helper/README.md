# Nextcloud → RaidPilot Migration Helper (private lab 0.1)

**Target is RaidPilot, not standalone Shelf.** This source-ready prototype imports a selected Nextcloud folder into a dedicated per-person local staging namespace, ready for later RaidPilot integration. It is intentionally fixture-only: no production connection, upload, container change, release or transfer.

## Try it now

On isolated Linux with Python 3.12+ and /tmp on tmpfs, extract the ZIP and run:

    PYTHONDONTWRITEBYTECODE=1 python -m unittest -v test_migration.py

This starts only synthetic loopback servers and temporary owner-only directories, exercises the actual CLI and automatically cleans up test files. No packages or network downloads required.

The command line uses two explicit stages. For a synthetic test server on loopback, with account alice and a folder named chosen:

    mkdir -m 700 /tmp/raidpilot-migration-fixture
    python migration.py preview --fixture --source http://127.0.0.1:PORT --user alice --scope chosen --destination /tmp/raidpilot-migration-fixture --limit-bytes 10000 --quota-bytes 10000 --reserve-bytes 1048576

Replace PORT with your synthetic server port. Enter its fixture password when prompted. The preview prints file count, directory count, total bytes, incremental bytes needed and a confirmation token. It creates no destination content. Repeat the same parameters with mode copy and --confirm TOKEN only after reviewing the preview. Re-running with the original token checks already-completed files by SHA-256 and resumes remaining files. A source manifest change requires a new preview. Source is never modified.

## Safety design

- Nextcloud connector uses authenticated WebDAV PROPFIND (Depth 0/1) and GET, dedicated account and explicit relative folder. Credentials held only in process memory; not passed on the command line or recorded. Normal certificate verification, no redirects or proxies; HTTPS required outside the fixture. This private CLI refuses all live endpoints before any request.
- Inventory bounded to 10,000 items, depth 40, XML size 8 MiB, and explicit positive byte ceiling. Unknown metadata, shared/mounted/external/encrypted content and invalid paths fail closed. File IDs/ownership/ACL mapping are not assumed. Strict ETags and size verified before and after download.
- Local fixture adapter is restricted to an owner-only directory on Linux tmpfs beneath /tmp, scoped to one account. Directories use no-follow directory descriptors. Staging writes are private (0600), streamed in 1 MiB blocks, read back with SHA-256, and published with an exclusive hard link, never overwriting an existing path. Existing identical files are verified and skipped; differing files halt the transfer. Partial failure retains completed files; retries are file-level rather than byte-level. After a hard process kill, review any orphan migration-part-* files in the isolated staging folder before retrying; the helper never performs broad cleanup. In ordinary exceptions the helper removes only its own temp file.
- Preview and copy check actual tmpfs free bytes, reserve and explicit app-level quota ceiling, and recheck before each file. This is NOT a verified production NAS quota. No logs with filenames, credentials or source content; aggregate status only.

## Production integration gates (all outstanding)

The current RaidPilot source has independent per-person hubs and per-service permission gates (hub/people.go, hub/auth.go). Its person's file folder can live inside the Shelf share (default People/<username>), and Documents uses the hub's shelfRoot. This is not proof of isolation or safe capacity for this deployment. The adapter intentionally stages in a separate namespace and cannot write to a real RaidPilot/Shelf root or SMB share.

Before a live version is enabled, independently validate exact destination person ID and mapping, authorization over only that user's file root, separate ownership and permissions, no cross-account listing/download or sharing, local volume identity and actual OS/filesystem/project quota, available capacity with reserve, and exclusive-safe atomic collision semantics. Import publication must use the validated scoped API/adapter, not filesystem guessing. S71 SMB is forbidden. Do not start a bulk copy onto S61 while capacity is critically low; currently reported 97% full. No live integration or real-capacity checks were performed.

For live Nextcloud, validate the exact trusted HTTPS origin and use a newly scoped app password created locally; never paste credentials into chat. The reusable Dav class implements the official contract, but the private CLI gate must remain until acceptance checks pass. Extra required metadata varies with Nextcloud version: missing values halt, not silently include uncertain storage. Source shares, calendars, contacts, versions, trash, passwords, notes metadata, tags, favorites, ACLs, app data and encryption keys are not migrated. Empty folders and ordinary current files only. Shared/mounted/E2EE resources are rejected. Timing metadata is best effort.

References:
- Nextcloud Basic File & Folder Operations: https://docs.nextcloud.com/server/latest/developer_manual/client_apis/WebDAV/basic.html
- RaidPilot per-person routing and ownership: https://github.com/elremeithi/s71-hub/blob/main/hub/people.go
- RaidPilot authentication: https://github.com/elremeithi/s71-hub/blob/main/hub/auth.go
- RaidPilot underlying Documents roots: https://github.com/elremeithi/s71-hub/blob/main/hub/documents.go
