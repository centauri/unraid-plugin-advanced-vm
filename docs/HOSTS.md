# Multiple-host inventory

Open **Advanced VM → Hosts** to read the local inventory and the inventories of up to eight configured peers. While monitoring is enabled, the visible host overview repeats the read at the sampling interval, at most once a minute. Each host shows its Unraid and plugin versions, observation time, VM count and VM names, states, vCPU counts and memory reported by libvirt. The local page and remote protocol identify a VM by the host identity together with its libvirt UUID. Hover over a VM name for its UUID.

## Pair a remote host

1. Install this plugin version or a compatible inventory protocol v1 build on both hosts. On the dashboard host, select an existing private pool directory under **Settings → Storage → State directory** and apply.
2. Under **Settings → Hosts & Connections**, choose **Create inventory pairing key**. Copy the entire restricted authorized-key line. The dedicated Ed25519 private key stays in the dashboard host’s state directory. Key creation is explicit and idempotent.
3. Using a trusted administrative session on the remote host, add that complete line to root’s OpenSSH authorized keys using the host’s usual persistent key management. Keep the leading `restrict,command="…"` options. The forced command accepts only `avm-inventory-v1`. It rejects shell requests and other commands. OpenSSH restricts forwarding, PTYs and user startup commands for this key. Remove the line to revoke the dashboard's access. [OpenSSH authorized keys](https://man.openbsd.org/sshd.8#AUTHORIZED_KEYS_FILE_FORMAT)
4. On the remote host, open **Hosts & Connections** and copy **This server’s SSH host key**. A trusted console can also read `/etc/ssh/ssh_host_ed25519_key.pub`. Return to the dashboard, choose **Add remote host** and enter a label, address, SSH port and the remote public host key. Select **Apply changes**, then open **Hosts**.

Confirm a changed SSH host key directly on the remote host before editing its pin. When a host appears through two endpoints, the dashboard flags the duplicate and displays its inventory once. An unreachable host, unavailable pairing identity or failed handshake appears on its own row. Refresh can recover when the connection returns.

Only opening or refreshing the overview requests remote data. Peer addresses and public host keys use the existing explicit settings writer. The private identity is pool-backed, and overview responses are transient. The remote command exports a bounded inventory. Remote XML, device paths, guest-agent commands, consoles and tasks are outside this protocol. Pairing does not delegate VM changes or startup ownership.

To remove a host, choose **Remove host** and **Apply changes** on the dashboard. Revoke its authorized-key line at the peer to remove the underlying SSH permission. If moving the dashboard state directory, re-enrol the public key available from the newly selected directory.

Offline relocation uses a separate restricted key and an explicit handover on the source. [Offline relocation](OFFLINE_RELOCATION.md)
