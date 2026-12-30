# Tetherdrive

Folders on your other machines as ordinary Windows drives, over SSH, from one tray icon. If you say so, AI agents can read chosen folders on those machines too, through MCP.

- Any number of machines, each with its own address, user, key, folder and drive letter.
- Nothing to install on the other machine: a normal SSH server is enough.
- A drive goes away when its machine stops answering, so Explorer doesn't hang, and comes back by itself.
- A letter that something else uses, a remembered network drive included, is never taken.
- Read only drives are held read only by the server, not by a flag on this side.

## Install

You need Windows 10 or 11, and an SSH key that already signs in to the machine without asking for a password.

1. Install the two programs that do the mounting:

   ```powershell
   winget install WinFsp.WinFsp
   winget install SSHFS-Win.SSHFS-Win
   ```

2. Download `tetherdrive.exe` from [Releases](https://github.com/Life-Experimentalist/tetherdrive/releases) and put it in a folder of its own, for example `%LOCALAPPDATA%\Programs\Tetherdrive`. It is not signed, so Windows may ask before it runs it the first time.
3. Start it, right-click the tray icon, choose **Edit settings**, and add your machines. Changes apply within a few seconds of saving. After that, the menu of each machine switches it on or off and picks its drive letter, without the file.
4. Tick **Start with Windows** if you want it at every sign-in.

To build it yourself, with Go 1.26 or newer:

```powershell
go build -trimpath -ldflags "-H windowsgui -s -w" -o tetherdrive.exe .
```

## Settings

The file is `%APPDATA%\Tetherdrive\config.json`.

```json
{
  "machines": [
    {
      "name": "Home server",
      "host": "server.example.com",
      "user": "me",
      "key_file": "C:/Users/me/.ssh/id_ed25519",
      "folder": "/home/me",
      "drive_letter": "T",
      "read_only": true,
      "agents": {
        "enabled": true,
        "folders": ["/home/me/projects"],
        "write": false
      }
    }
  ]
}
```

| Setting | Meaning | If left out |
|---|---|---|
| `name` | What the menu and the agents call it | needed |
| `host`, `user` | Where to sign in, and as whom | needed |
| `off` | Switched off: no drive, nothing for agents. The menu sets this | false |
| `port` | SSH port | 22 |
| `key_file` | Private key. The key stays where it is, Tetherdrive only passes its path to SSH | SSH's own default keys |
| `folder` | The folder that becomes the drive | `/` |
| `drive_letter` | D to Z | no drive, agents only |
| `read_only` | The server refuses every write | false |
| `sftp_server` | Path of the SFTP program on the machine, used for read only drives and for agents | `/usr/lib/openssh/sftp-server` (Debian, Ubuntu). Fedora has `/usr/libexec/openssh/sftp-server` |
| `options` | More options for sshfs, such as `"compression=yes"` | none |
| `agents` | See below | off |

`sshfs_win_path`, beside `machines`, says where `sshfs-win.exe` is if it is not in Program Files. A setting that Tetherdrive does not know is refused, so a spelling mistake cannot quietly turn `read_only` off. While the file has a mistake, the drives that run stay as they are and the menu says what is wrong.

The first time a drive connects to a new machine, its host key is accepted and remembered in your `known_hosts`. A key that changes later is refused.

## Agents (MCP)

This is off until you set `agents.enabled` and list `agents.folders` for a machine. Open project folders, not a whole home folder, since keys and `.env` files in an opened folder can be read too. Then add the program to your agent's MCP settings:

```json
{
  "mcpServers": {
    "tetherdrive": {
      "command": "C:/Users/me/AppData/Local/Programs/Tetherdrive/tetherdrive.exe",
      "args": ["mcp"]
    }
  }
}
```

| Tool | What it does |
|---|---|
| `list_machines` | The machines and folders you opened |
| `list_folder`, `read_file`, `find_files` | Look around in those folders |
| `write_file` | Create or replace a text file, only where `write` is true and `read_only` is not |

What holds it back:

- There is no tool that runs a command, and none that deletes, moves or renames.
- Only the listed folders can be reached. Links are followed first and checked after, so a link that leads out of a folder is refused.
- Without `write`, the server itself is started read only.
- Agents never accept a new host key: connect the drive once, or run `ssh` once, first.
- Every action is written to `%LOCALAPPDATA%\Tetherdrive\agents.log` before it happens, with its result after. If the log can't be written, the action is refused.

These limits are for this program. An agent that also has a shell on your PC can use your SSH key and your drives directly, and nothing here can stop that.

## Good to know

- Logs are in `%LOCALAPPDATA%\Tetherdrive` (**Open logs** in the menu).
- `tetherdrive on NAME` and `tetherdrive off NAME` switch a machine from a script, as the menu does.
- The menu and these commands write the settings file again, so its layout can change. Everything in it is kept.
- Two machines may have the same letter as long as only one is switched on. Switching the other one on in the menu offers to switch the first one off in the same step.
- Starting Tetherdrive while it runs opens its menu.
- Set `TETHERDRIVE_DIR` to keep settings and logs in another folder, and to run a second copy beside the first.
- To remove it: untick **Start with Windows**, quit, then delete the program and the two folders above.

## Tests

`go test .` runs the settings tests anywhere. The agent tests need OpenSSH's `sftp-server` on the machine that runs them (Linux). The drive tests run on Windows when `TETHERDRIVE_TEST_CONFIG` names a settings file whose first machine has a free letter and a folder that may be written.

## Licence

[Apache 2.0](LICENSE). The licences of the Go packages built into the program are in [THIRD-PARTY.txt](THIRD-PARTY.txt).
