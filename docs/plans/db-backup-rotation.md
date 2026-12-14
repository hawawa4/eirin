# Plan: rotate the database backups

Status: proposed 2026-12-14, not implemented.

## Problem

`startAutoBackup` (`internal/app/backup.go`, started from `internal/app/startup_desktop.go`) writes a full copy of the database every 30 minutes while the app runs, as `prefs_<YYYY-MM-DDTHHMMSS>.db` next to `prefs.db` in `~/.config/eirin/`. Nothing ever deletes the copies. By 2026-12-14 there were 175 of them, about 25–35 MB each (4.2 GB), going back to June. They were cleaned up by hand, keeping the last 3 days.

## Policy

After every backup, keep:

1. **every backup from the last 48 hours**, and
2. **always the most recent backup**, however old it is. If the app hasn't run for two weeks, the last copy before that still exists.

Delete every other automatic backup.

## Design

- **The rotation logic lives in `internal/store`,** next to `VacuumInto`, not in `internal/app`, which holds only Wails handlers. Add a pure function that is easy to test:
  ```go
  // PruneBackups deletes automatic backups of dbPath older than keepFor,
  // always keeping the newest one. Returns the deleted paths.
  func PruneBackups(dbPath string, now time.Time, keepFor time.Duration) ([]string, error)
  ```
- **Matching is strict.** A file is a backup only if its name is exactly `<base>_<2006-01-02T150405><ext>` for the live database's base name and extension. Never touch `prefs.db` itself, its `-wal`/`-shm` files, `*.bak`, or anything else in the folder.
- **Age comes from the timestamp in the file name, not the mtime.** Copying or restoring files changes mtimes. A name that doesn't parse is not a backup and is left alone.
- **Newest means the latest parsed timestamp.** Find it first and exclude it from deletion before applying the 48 h cut.
- **When it runs:**
  - after every successful `BackupDatabase` call (auto and manual), and
  - once at desktop startup, so a long-unused install gets trimmed without waiting 30 minutes.
- **Errors don't stop backups.** A file that can't be deleted is logged with `slog.Warn`, and backing up continues.
- **Read-only mode:** prune only when `requireWritable()` passes, as `BackupDatabase` already does.

## Size check (open question 1)

Keeping everything from 48 hours at a 30-minute interval means up to 96 copies, about 3 GB if the app is open all day. Proposed default: **skip the backup if the database hasn't changed** since the last one. Check SQLite's `PRAGMA data_version` on the store's connection, or compare a hash of the new copy with the newest backup and delete the new copy if they match. Most 30-minute ticks would then write nothing.

## Manual backups (open question 2)

The Settings → Database "Back up" button (`frontend/src/components/settings/DatabaseSection.svelte`) calls the same `BackupDatabase`. Someone who presses it probably expects that copy to stay. Proposed default: name manual backups `prefs_manual_<timestamp>.db`. The strict name match then excludes them from rotation automatically, and the Settings text should say that manual backups are kept until the user deletes them.

## Tests

`internal/store/backup_rotate_test.go`, a table test against a temp dir with a fixed `now`:

- backups at −1 h, −47 h, −49 h, −30 d → keeps −1 h and −47 h, deletes −49 h and −30 d;
- only old backups (−5 d, −10 d) → keeps −5 d (newest), deletes −10 d;
- unrelated files (`prefs.db`, `prefs.db-wal`, `bk.bak`, `prefs_manual_…db`, `prefs_garbage.db`, `other_2026-12-01T000000.db`) are never deleted;
- empty folder → no error.

Add `PruneBackups` to the writable-guard test in `internal/app/writable_test.go` if it's exposed through `App`.

## Steps

1. `store.PruneBackups` + tests (`just test`).
2. Call it from `BackupDatabase` after a successful copy and once in `startAutoBackup` before the ticker loop.
3. Skip-if-unchanged (open question 1).
4. Manual backup naming + Settings text (open question 2).
5. `just check` and `just lint`.
