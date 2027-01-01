---
name: tetherdrive
description: Use when working with files on another machine that Tetherdrive mounts as a Windows drive (S:, R: and such), when a drive shows "(disconnected)", or when asked to add, turn on or off, or diagnose a Tetherdrive machine or its MCP tools.
---

# Tetherdrive

Skill version: {{version}}. Tetherdrive rewrites this file when it starts, so check
`version` below if something here does not match what you see.

The program is `{{exe}}`. It has no console output of its own, so capture it:

```powershell
& "{{exe}}" version | Out-String
```

## What it does

Folders on SSH servers appear as Windows drive letters. The settings file is
`%APPDATA%\Tetherdrive\config.json`: each entry in `machines` has `name`, `host`,
`user`, `drive_letter`, `folder`, `icon`, `read_only`, `off` and `agents`. Unknown keys are
refused. Changes apply within a few seconds of saving.

| Command | Effect |
|---|---|
| `tetherdrive on NAME` / `off NAME` | Turns a machine on or off |
| `tetherdrive mcp` | MCP server with `list_machines`, `list_folder`, `read_file`, `find_files`, `write_file` |
| `tetherdrive version` | The installed version |
| `tetherdrive skill` | Writes this skill again |

## Working with a mounted drive

- It is a network drive. Walking a large tree, or a tool that reads every file, is
  slow. Search and build on the machine itself over SSH when you can.
- `NAME (disconnected)` is a stand-in: the machine is unreachable. It holds one note
  that says why, and refuses every save. Do not retry writes in a loop.
- When no drive letter is there at all, the user may have pressed **Disconnect all**
  in the panel. Do not bring the drives back; ask them.
- A drive with `read_only` true is read only on the server. Do not try to get around it.
- Never turn a machine off, or quit the program, while something may be copying to it.
  Ask the user first.
- Do not turn on `agents`, add `agents.folders`, set `write` to true or clear
  `read_only` unless the user asks for that change.

## When something is wrong

Read `%LOCALAPPDATA%\Tetherdrive\tetherdrive.log`. Agent actions are in `agents.log`
beside it. WinFsp and SSHFS-Win must be installed. The SSH key must sign in without
asking for a password.
