# procshed

Lightweight container tool using Linux namespaces. Sits between chroot and Docker — provides namespace isolation without the full container platform.

## Overview

procshed creates isolated containers from a template rootfs directory (e.g., debootstrap output) using PID, Mount, UTS, IPC, and Net namespaces. Each container gets its own copy of the template, so changes inside a container persist across stop and start. Network infrastructure (bridges, masquerade) is delegated to [netshed](https://github.com/zinrai/netshed).

## Requirements

- Linux kernel with namespaces support
- Root privileges
- [netshed](https://github.com/zinrai/netshed)

## Quick Start

### 1. Prepare rootfs

```bash
$ sudo mkdir -p /var/local/procshed/rootfs
$ sudo debootstrap --variant=minbase bookworm /var/local/procshed/rootfs/bookworm
```

### 2. Create network infrastructure

`netshed.yaml.example` defines a bridge with masquerade for internet access:

```bash
$ sudo netshed create -config netshed.yaml.example
```

### 3. Create and start containers

`procshed.yaml.example` defines three containers connected to the bridge. Two are assigned static IP addresses; one is attached without an IP address.

`create` copies the template rootfs to `/var/local/procshed/containers/<name>/rootfs` for each container that does not have one yet. `start` starts the created containers.

```bash
$ sudo procshed create -config procshed.yaml.example
$ sudo procshed start -config procshed.yaml.example
```

### 4. Use containers

List containers and their state

```bash
$ sudo procshed list
```

Execute command in a container

```bash
$ sudo procshed exec web /bin/bash
```

### 5. Stop and delete

`stop` stops the containers and keeps their rootfs; `start` resumes from it. `delete` removes the rootfs of the containers, and refuses while any of them is running.

```bash
$ sudo procshed stop -config procshed.yaml.example
$ sudo procshed delete -config procshed.yaml.example
$ sudo netshed delete -config netshed.yaml.example
```

## Configuration

| Field | Required | Description |
|-------|----------|-------------|
| rootfs | yes | Path to the template rootfs directory, copied by `create` |
| hostname | no | Container hostname (defaults to container name) |
| networks | no | List of network connections |
| networks[].bridge | yes | Existing bridge to connect to |
| networks[].address | no | IP address in CIDR notation. If omitted, the interface is brought up without an address or default route |

### Network without IP assignment

To attach a container to a bridge without assigning an IP address, omit the `address` field. The veth pair is created and brought up, but no address or default route is configured inside the container. This is useful when the container is expected to assign its own address from inside (for example, from a process run via `exec`).

```yaml
containers:
  raw:
    rootfs: /var/local/procshed/rootfs/bookworm
    networks:
      - bridge: vm0
```

## License

This project is licensed under the [MIT License](./LICENSE).
