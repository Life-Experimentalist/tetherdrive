#!/bin/sh
# Tetherdrive: the details of this machine, for filling in the form on the PC.
#
#   curl -fsSL https://tetherdrive.vkrishna04.me/share.sh | sh
#
# Run it on the OTHER machine (a Linux box, a Raspberry Pi, a Mac, or a phone in
# Termux). It only looks: it installs nothing, changes nothing, writes no file and
# sends nothing anywhere. Where something is missing it prints the command you
# could run yourself. Plain POSIX sh, and only tools that a phone in Termux has too.

PATH="$PATH:/sbin:/usr/sbin:/usr/bin:/bin"

have() { command -v "$1" >/dev/null 2>&1; }
say() { printf '%s\n' "$*"; }
row() { printf '  %-16s %s\n' "$1" "$2"; }

os=$(uname -s 2>/dev/null)
termux=
case "${PREFIX:-}" in */com.termux/*) termux=1 ;; esac
[ -d /data/data/com.termux ] && termux=1

user=$(id -un 2>/dev/null)
[ -n "$user" ] || user=$(whoami 2>/dev/null)
[ -n "$user" ] || user=${USER:-}
home=${HOME:-}

# ---- the port ----

port=22
[ -n "$termux" ] && port=8022
conf=/etc/ssh/sshd_config
[ -n "$termux" ] && conf=${PREFIX}/etc/ssh/sshd_config
# The first Port line wins in sshd, and the drop-in folder is read before the main file.
configured=$(cat "$conf.d"/*.conf "$conf" 2>/dev/null |
  sed -n 's/^[[:space:]]*[Pp][Oo][Rr][Tt][[:space:]][[:space:]]*\([0-9][0-9]*\).*/\1/p' | sed -n 1p)
[ -n "$configured" ] && port=$configured

# ---- is an SSH server listening ----
# ssh is "yes", "no", or "unknown" when this machine does not let us look.

ssh=unknown
how=
socks=$( { ss -ltn || netstat -ltn || netstat -an; } 2>/dev/null </dev/null | grep -i listen)
if [ -n "$socks" ]; then
  if printf '%s\n' "$socks" | grep -Eq "[.:]$port[[:space:]]"; then ssh=yes; else ssh=no; fi
elif have nc && nc -z 127.0.0.1 "$port" >/dev/null 2>&1 </dev/null; then
  ssh=yes
elif have pgrep && pgrep -x sshd >/dev/null 2>&1; then
  ssh=yes
  how=" (an sshd process is running; the port was not checked)"
fi
case $ssh in
  yes) sshsays="listening on port $port$how" ;;
  no) sshsays="NOT listening on port $port" ;;
  *) sshsays="could not tell (this machine does not let a script look)" ;;
esac

# ---- the addresses: "address interface" lines, from whichever tool works ----

from_ip() {
  have ip || return 0
  ip -o -4 addr show 2>/dev/null </dev/null |
    sed -n 's/^[0-9]*: *\([^ ]*\) *inet \([0-9.]*\)\/.*/\2 \1/p'
}
from_ifconfig() {
  have ifconfig || return 0
  ifconfig 2>/dev/null </dev/null |
    sed -n -e '/^[^[:space:]]/{s/^\([^[:space:]:]*\).*/\1/;h;}' \
           -e '/inet /{s/.*inet \(addr:\)\{0,1\}\([0-9.]*\).*/\2/;G;s/\n/ /;p;}'
}
from_hostname() {
  have hostname || return 0
  hostname -I 2>/dev/null </dev/null | tr ' ' '\n' |
    grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' | sed 's/$/ -/'
}
from_route() {
  have ip || return 0
  ip route get 1.1.1.1 2>/dev/null </dev/null |
    sed -n 's/.* dev \([^ ]*\).* src \([0-9.]*\).*/\2 \1/p; s/.* src \([0-9.]*\).* dev \([^ ]*\).*/\1 \2/p'
}

addrs=
for source in from_ip from_ifconfig from_hostname from_route; do
  addrs=$($source | grep -Ev '^(127\.|169\.254\.|0\.)' | grep -E '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+ ')
  [ -n "$addrs" ] && break
done

# What an interface name or address range suggests.
hint() {
  case $1 in
    100.6[4-9].* | 100.[7-9][0-9].* | 100.1[01][0-9].* | 100.12[0-7].*) v=1 ;;
    *) v= ;;
  esac
  case $2 in
    tailscale* | wg* | tun* | utun* | zt* | ppp* | *[Ww]arp*) v=1 ;;
    docker* | br-* | veth* | virbr* | lxc* | cni* | flannel* | podman*) say "a container network, probably not the one you want"; return ;;
  esac
  [ -n "$v" ] && say "looks like a VPN: it stays the same when Wi-Fi changes"
}

# The one to suggest: a VPN address if there is one, else the first.
best=
while read -r a i; do
  [ -n "$a" ] || continue
  case $(hint "$a" "$i") in looks*) best=$a; break ;; esac
done <<EOF
$addrs
EOF
[ -n "$best" ] || best=$(printf '%s\n' "$addrs" | sed -n '1s/ .*//p')

# ---- the rest ----

sftp=
for p in /usr/lib/openssh/sftp-server /usr/libexec/openssh/sftp-server /usr/lib/ssh/sftp-server \
         /usr/libexec/sftp-server /usr/lib/sftp-server "${PREFIX:-/nonexistent}/libexec/sftp-server"; do
  [ -x "$p" ] && { sftp=$p; break; }
done

keys=0
if [ -r "$home/.ssh/authorized_keys" ]; then
  keys=$(grep -Evc '^[[:space:]]*(#|$)' "$home/.ssh/authorized_keys" 2>/dev/null)
fi

# ---- what it found ----

say ""
say "Tetherdrive: the details of this machine"
say "(This only looked. Nothing was installed, changed or sent.)"
say ""
row "User" "$user"
row "SSH server" "$sshsays"
row "Port" "$port"
if [ -n "$addrs" ]; then
  printf '%s\n' "$addrs" | { n=0; while read -r a i; do
    h=$(hint "$a" "$i")
    l=; [ "$n" = 0 ] && l=Addresses
    n=$((n + 1))
    if [ "$i" = "-" ]; then row "$l" "$a${h:+   ($h)}"; else row "$l" "$a   $i${h:+   ($h)}"; fi
  done; }
else
  row "Addresses" "none found by a script on this machine"
fi
if [ -n "$sftp" ]; then row "SFTP program" "$sftp"; else row "SFTP program" "not found here (only read only drives and agent access need it)"; fi
row "Signing in" "$keys public key(s) in ~/.ssh/authorized_keys"
if [ -n "$termux" ]; then
  row "Folder" "$home (or ~/storage/shared for the phone's own files, after termux-setup-storage)"
else
  row "Folder" "$home"
fi

# ---- what to type into Tetherdrive ----

say ""
say "In Tetherdrive on the PC, click the tray icon, press + and fill in:"
row "Name" "anything you like"
row "Address" "${best:-(see the note about addresses below)}"
[ "$port" = 22 ] || row "Port" "$port"
row "User" "$user"
row "Key file" "the PC's private key (empty uses the ones SSH finds by itself)"
row "Folder" "$home"
if [ -n "$(printf '%s\n' "$addrs" | sed -n 2p)" ]; then
  row "Other addresses" "the others above except container networks, with commas between (optional)"
fi
say "A phone's Wi-Fi address changes. If this machine has a VPN address (Tailscale,"
say "WARP and the like) that the PC has too, use that one as the Address."

# ---- what is missing, and the command to run yourself ----

todo=
note() { if [ -z "$todo" ]; then say ""; say "Still to do on this machine (run these yourself, this script does not):"; todo=1; fi; say "$1"; }

if [ "$ssh" = no ] || [ "$ssh" = unknown ]; then
  [ "$ssh" = unknown ] && note "" && note "  The SSH server could not be checked from here. If it is not on yet:"
  if [ -n "$termux" ]; then
    note ""
    note "  Termux: the SSH server"
    note "    pkg install openssh"
    note "    sshd"
    note "    termux-wake-lock        # keeps Android from putting it to sleep"
    note "  It listens on port 8022 and must be started again after a restart of the phone."
  elif [ "$os" = Darwin ]; then
    note ""
    note "  macOS: turn on Remote Login"
    note "    sudo systemsetup -setremotelogin on"
    note "  or System Settings, General, Sharing, Remote Login."
  else
    note ""
    note "  Linux: the SSH server (the first line is the one for this system if it can tell)"
    if have apt-get; then note "    sudo apt install openssh-server && sudo systemctl enable --now ssh"
    elif have dnf; then note "    sudo dnf install openssh-server && sudo systemctl enable --now sshd"
    elif have pacman; then note "    sudo pacman -S openssh && sudo systemctl enable --now sshd"
    elif have apk; then note "    sudo apk add openssh && sudo rc-update add sshd && sudo rc-service sshd start"
    else note "    install your system's OpenSSH server package and start it"
    fi
    note "  On a Raspberry Pi you can also turn SSH on in sudo raspi-config, Interface Options."
  fi
fi

if [ -z "$addrs" ]; then
  note ""
  note "  Addresses: this machine would not list them to a script."
  if [ -n "$termux" ]; then
    note "    Open Android Settings, Wi-Fi, the network you are on, and read the IP address there,"
    note "    or install the tools that list them:  pkg install net-tools iproute2"
  else
    note "    Try: ip addr   or   ifconfig   and read the inet lines."
  fi
fi

if [ "${keys:-0}" = 0 ]; then
  note ""
  note "  Signing in: no public key is in ~/.ssh/authorized_keys yet."
  note "    On the PC, in PowerShell (it makes a key first if there is none):"
  note "      if (!(Test-Path \$env:USERPROFILE\\.ssh\\id_ed25519.pub)) { ssh-keygen -t ed25519 }"
  note "      Get-Content \$env:USERPROFILE\\.ssh\\id_ed25519.pub"
  note "    Then here, with that one line pasted in place of the words:"
  note "      mkdir -p ~/.ssh && chmod 700 ~/.ssh"
  note "      echo 'PASTE THE LINE HERE' >> ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys"
fi

say ""
exit 0
