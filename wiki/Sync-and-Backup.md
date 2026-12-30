**Sync and backup** keeps two folders in step, in any two locations: this computer, a USB disk, a cloud, a network drive or another EDX Drive.

| | Backup | Two-way sync |
|---|---|---|
| New and changed files | go from the first to the second | go both ways |
| Deleted files | stay in the second | are deleted from the other |
| Good for | photos to a NAS | documents on two computers |

Choose how often it runs, or only when you ask. It runs while EDX Drive is on.

## When both sides change

Both are kept. The newer keeps its name, and the other is put beside it as `Letter (older, 2026-01-31 14.05).docx`, on both sides. If a file was deleted on one side and changed on the other, the change wins.

## What stops it deleting things by mistake

- If most of the files have gone from one side since last time, nothing is changed and it asks you to look. That's what an unplugged disk looks like. **Go on anyway** if you meant it.
- Anything it deletes or replaces goes to the bin for 30 days, on folders and cloud accounts. **Network drives have no bin.**

## Limits

- Folders it isn't allowed into are left alone on both sides.
- Two files whose names differ only in capitals can't both go to a phone, a Mac or Windows. It says so and leaves both alone.
- It compares sizes and dates, and only reads a whole file when it has to.
- Links (symlinks) aren't followed out of a location.
- A backup in the same house isn't safe from fire or theft. Keep one somewhere else too.
