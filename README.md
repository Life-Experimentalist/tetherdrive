# Tetherdrive

Folders on your other machines as ordinary Windows drives, over SSH, from one tray icon. If you say so, AI agents can read chosen folders on those machines too, through MCP.

Website: <https://tetherdrive.vkrishna04.me>

- Any number of machines, each with its own address, user, key, folder and drive letter.
- Nothing to install on the other machine: a normal SSH server is enough.
- A drive goes away when its machine stops answering, so Explorer doesn't hang, and comes back by itself.
- A machine can have several addresses, such as a VPN one and one on your home network. The drive uses one that works and moves to another when it goes silent.
- A letter that something else uses, a remembered network drive included, is never taken.
- Read only drives are held read only by the server, not by a flag on this side.

## Install

You need Windows 10 or 11, and an SSH key that already signs in to the machine without asking for a password. In PowerShell:

```powershell
irm https://tetherdrive.vkrishna04.me/install.ps1 | iex
```

The [script](docs/install.ps1) adds WinFsp and SSHFS-Win through winget if they are missing, downloads the latest release, checks it against the release's SHA-256, puts it in `%LOCALAPPDATA%\Programs\Tetherdrive` and starts it. Run it again to update: it replaces the same copy, warns about copies running from elsewhere, and keeps **Start with Windows** pointing at it.

The program is not code signed. A download made by the script carries no web mark, so SmartScreen does not ask about it. A PC with Smart App Control or a strict antivirus may still block it.

To compile it on your own PC instead of downloading a binary (needs Go 1.26 or newer):

```powershell
& ([scriptblock]::Create((irm https://tetherdrive.vkrishna04.me/install.ps1))) -FromSource
```

Then click the tray icon, press **+** and fill in your machine. **Save** connects it. Turn on **Start with Windows** under **Settings** (the gear) if you want it at every sign-in.

From a clone:

```powershell
go build -trimpath -ldflags "-H windowsgui -s -w" -o tetherdrive.exe .
```

### Real disks

The installer asks for permission once to set `MountUseMountmgrFromFSD` for
WinFsp. With it, the drives are registered with Windows as real disks, so disk
tools and programs run as administrator see them too. Without it they are only
there for your ordinary programs. Other accounts on the PC can see that a real
disk is there, but only you can list or read its files. Your own antivirus or
search indexing may read them over the network.

### Uninstall

```powershell
& ([scriptblock]::Create((irm https://tetherdrive.vkrishna04.me/install.ps1))) -Uninstall
```

This removes the program, Start with Windows and, if the installer set it, the
WinFsp setting. Your settings file stays.

### A skill for AI agents

From version 0.6.0, `tetherdrive skill` writes [a skill](skills/tetherdrive/SKILL.md) that tells an agent how to work with the drives, into `.claude\skills` and `.agents\skills` in your user folder. It carries the version of the program, and Tetherdrive rewrites it at every start, so an update brings the skill with it.

## The panel

Clicking the tray icon opens a small panel with every machine, its state and a switch for it. Click a machine to change its name, addresses, sign-in, folder, drive letter, icon, read only and agent access, or to remove it. **+** adds one. **Disconnect all** removes every drive at once and ends its `ssh` processes, and AI agents are refused too, while the icon stays. **Reconnect now** brings them back, or pick 30 minutes, 1 hour or 3 hours and they come back by themselves. It stays that way through a restart.

Nothing opens or pops up by itself. Notes by the clock only answer something you just did. The gear has **Start with Windows**, the settings file, the log folder and **Quit**. The panel follows the light or dark setting of Windows and can be used with the keyboard alone.

The tray icon is a green tick when every drive is connected, amber dots while one is connecting or can't be reached, a red `!` when something needs you, and a grey ring when nothing is turned on. A machine shows one of these, with why and what to do below it:

| Shown | Meaning |
|---|---|
| connected | The files are on the drive letter. If the machine has several addresses, it says which one is in use |
| connecting... | Give it up to a few minutes on a slow connection |
| not answering | The connection is silent. The drive is taken down if this lasts more than a few seconds |
| can't reach it, trying again | The machine is off, or your network or VPN is down. The panel says what happened at each address |
| needs your attention | Only you can fix this, for example a letter in use or a wrong key |
| off | You turned it off |

## When a machine is away

Windows waits for a drive that doesn't answer, and This PC hangs with it. So a drive that goes silent is taken down after about 6 seconds, and a small stand-in takes its letter until the machine is back:

- It is called `NAME (disconnected)` in This PC and answers at once, because it runs on your PC.
- It holds one note that says what is wrong. Everything else gives "The network location cannot be reached" instead of "not found".
- It refuses every save, so nothing can end up in a place that goes away.

The real drive comes back by itself once the server answers within 3 seconds.

An Explorer window that asks for something in the moment the connection breaks still waits for those few seconds. During a big copy the server may answer slowly, so a drive whose server still takes new connections gets 30 seconds. The text in Explorer's own error message comes from Windows and can't be changed.

## Settings

The panel changes these for you. They are kept in `%APPDATA%\Tetherdrive\config.json`, which you can also edit by hand; changes apply within a few seconds of saving. `sftp_server`, `options` and `sshfs_win_path` can be set only there.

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
| `name` | What the panel and the agents call it | needed |
| `host`, `user` | Where to sign in, and as whom | needed |
| `other_hosts` | More addresses of the same machine, such as `["192.0.2.10"]`. See below | none |
| `off` | Turned off: no drive, nothing for agents. The panel sets this | false |
| `port` | SSH port | 22 |
| `key_file` | Private key. The key stays where it is, Tetherdrive only passes its path to SSH | SSH's own default keys |
| `folder` | The folder that becomes the drive | `/` |
| `drive_letter` | D to Z | no drive, agents only |
| `icon` | Icon of the drive: `server`, `board`, `desktop`, `laptop`, or the full path of an `.ico` file. Grey while disconnected | `server` |
| `read_only` | The server refuses every write | false |
| `sftp_server` | Path of the SFTP program on the machine, used for read only drives and for agents | `/usr/lib/openssh/sftp-server` (Debian, Ubuntu). Fedora has `/usr/libexec/openssh/sftp-server` |
| `options` | More options for sshfs, such as `"compression=yes"` | none |
| `agents` | See below | off |

`sshfs_win_path`, beside `machines`, says where `sshfs-win.exe` is if it is not in Program Files. A setting that Tetherdrive does not know is refused, so a spelling mistake cannot quietly turn `read_only` off. While the file has a mistake, the drives that run stay as they are and the panel says what is wrong.

The first time a drive connects to a new machine, its host key is accepted and remembered in your `known_hosts`. A key that changes later is refused.

### Several addresses

With `other_hosts`, `host` is tried first and the others two seconds later, or at once if `host` fails. The first one where an SSH server answers is used. When the address in use stops answering and another one works, the drive closes and opens again through that one, usually within half a minute. Files that are open at that moment have to be opened again. It then stays there for as long as that address works.

All the addresses must lead to the same machine, on the same port. The others are checked against the host key known for `host`, so connect through `host` once first. A different machine at one of them, as can happen on somebody else's network, is left out.

An address on your own Wi-Fi or Ethernet network, such as `192.168.1.20` while the PC is on `192.168.1.x`, is tried before `host`. So with a VPN address as `host` and the home address in `other_hosts`, the drive goes straight over the home network when it connects at home, and over the VPN elsewhere. A drive that is already up over the VPN stays there until that connection stops.

You don't have to type those addresses. After a drive connects, Tetherdrive asks the machine what addresses it has (`hostname -I`, which Linux has) and remembers each one that lets you in, on your home network or through a VPN. It asks again every half hour while connected, so a new address or a VPN you add later is picked up. A VPN address stays while that VPN is off on your PC. An address is forgotten when the machine no longer has it, or when it hasn't let you in for 30 days, as happens after you uninstall a VPN. A VPN that only the machine has is never saved. They are kept in `%LOCALAPPDATA%\Tetherdrive\addresses.json`.

An address that starts with `fe80:` works only on the same network as the machine, so it is tried before `host`. Many machines keep that address when the router gives them a new IP.

## Linux and macOS (first version)

On Linux this has been tried once, on Ubuntu 24.04 (arm64): mounting read only, remounting after a dropped and after a frozen connection, and unmounting on stop. Big copies and writing have not been tried, and nothing has been run on a Mac. Expect rough edges and please report them.

There is no tray icon or panel. One command keeps the machines mounted while it runs:

```sh
tetherdrive mount
```

It needs `sshfs` (Debian and Ubuntu: `sudo apt install sshfs`; macOS: macFUSE and sshfs for it) and an SSH key that signs in without a password. Every machine in the settings that is not `off` is mounted in a folder of its name under `~/Tetherdrive`, such as `~/Tetherdrive/Home server`. `drive_letter` and `icon` are ignored. The settings file is the same as above, in `~/.config/Tetherdrive/config.json` on Linux and `~/Library/Application Support/Tetherdrive/config.json` on macOS. It is read once at the start, so restart the command after a change. The addresses it learns are kept in `~/.cache/Tetherdrive` (`~/Library/Caches/Tetherdrive` on macOS).

- It picks an address and learns new ones as on Windows. An address on a Wi-Fi or Ethernet network of this machine (an adapter that broadcasts, which a Docker bridge also does) goes before the others, and a VPN adapter does not count as one.
- A mount whose server says nothing for 15 seconds is taken down, and it is mounted again once the server answers. It does not move to a better address while it is mounted.
- `read_only` is held by the server (`-R`) and by the mount itself.
- Ctrl-C or SIGTERM unmounts everything and ends the command. A second one ends it at once.
- It does not start at login. Use a systemd user service or a launchd agent for that.

`tetherdrive mcp` works the same here as on Windows.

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

- Logs are in `%LOCALAPPDATA%\Tetherdrive` (**Settings**, **Open the log folder** in the panel).
- `tetherdrive on NAME` and `tetherdrive off NAME` turn a machine on or off from a script, as the panel does.
- The panel and these commands write the settings file again, so its layout can change. Everything in it is kept.
- Two machines may have the same letter as long as only one is on. Turning on the other one in the panel offers to turn the first one off in the same step.
- Starting Tetherdrive while it runs opens its panel.
- Set `TETHERDRIVE_DIR` to keep settings and logs in another folder, and to run a second copy beside the first.
- To remove it: turn off **Start with Windows**, choose **Quit Tetherdrive**, then delete the program and the two folders above.

## Tests

`go test .` runs the settings tests anywhere. The agent tests need OpenSSH's `sftp-server` on the machine that runs them (Linux). The drive tests run on Windows when `TETHERDRIVE_TEST_CONFIG` names a settings file whose first machine has a free letter and a folder that may be written.

## Licence

[Apache 2.0](LICENSE). The licences of the Go packages built into the program are in [THIRD-PARTY.txt](THIRD-PARTY.txt).
