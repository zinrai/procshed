# Design

procshed is influenced by the approach of [MINCS](https://github.com/mhiramat/mincs) (Mini Container Shellscripts).

procshed delegates network infrastructure to [netshed](https://github.com/zinrai/netshed) and provides isolation through Linux namespaces. Each container runs on its own copy of a template rootfs.

```mermaid
graph TB
    subgraph netshed
        A[Bridge creation]
        B[Gateway IP assignment]
        C[iptables masquerade]
    end
    subgraph procshed
        D[veth pair creation]
        E[veth-to-bridge attachment]
        F[veth moved into container netns]
        G[IP address assignment in container]
    end
    A --> E
```

From procshed's perspective, a bridge created by netshed is simply an existing L2 switch — procshed just plugs a cable into it.

## Lifecycle

```
 (none) --create--> stopped --start--> running
   ^                 |  ^                |
   +-----delete------+  +------stop------+
```

| Command | Acts on                 | Skips                           | Refuses when                  |
|---------|-------------------------|---------------------------------|-------------------------------|
| create  | rootfs                  | containers with a rootfs        | -                             |
| start   | init process and veths  | running containers              | any container is not created  |
| stop    | init process and veths  | stopped containers              | -                             |
| delete  | rootfs                  | -                               | any container is running      |

Every command acts on all containers in the config. A config is the unit that is operated on together; containers that need to be operated on separately belong in separate configs. `start` and `delete` check every container before acting on any, so a config is not left partly started or partly deleted.

The state of a running container lives in `/run/procshed/<name>/state.json`. Because `/run` is a tmpfs, a reboot leaves every container stopped, with its rootfs kept.

## Rootfs

`create` copies the template with `cp -a --reflink=auto` into `/var/local/procshed/containers/<name>/rootfs`. The copy goes to `rootfs.tmp` first and is renamed when complete. On a filesystem with reflink support (btrfs, XFS) the copy is instant and shares blocks with the template.

The copy is a snapshot of the template at the time of `create`. Later changes to the template, or to `rootfs` in the config, do not reach a container that already exists; `delete` and `create` it to start over from the template.

overlayfs is not used. An upper layer only makes sense on top of the lower layer it was written against: once the template is updated, files copied up from the old template would be mixed with the new one. Keeping the upper layer across stop and start would therefore require the template to never change. A full copy has no such dependency.

## Isolation Level

### What is implemented

| Item                        | Description                                                                 |
|-----------------------------|-----------------------------------------------------------------------------|
| PID namespace               | Only processes within the container are visible from inside                 |
| Mount namespace + rootfs    | Filesystem changes do not affect the host or the template                   |
| UTS namespace               | Hostname is independent per container                                       |
| IPC namespace               | System V IPC (shared memory, semaphores) is isolated                        |
| Net namespace               | Network interfaces, routing tables, and iptables are isolated               |
| /proc mount                 | Provides a /proc corresponding to the PID namespace                         |
| /sys read-only bind mount   | Exposes kernel device information as read-only                              |
| /dev on tmpfs               | The rootfs's own /dev is hidden; nothing written to /dev persists           |
| /dev individual bind mount  | Only /dev/null, /dev/zero, /dev/random, /dev/urandom, /dev/tty are provided |
| /dev/pts newinstance        | Pseudo-terminal set independent from the host                               |
| /dev/shm on tmpfs           | POSIX shared memory private to the container                                |

### What is not implemented

| Item                   | Description                                                                   |
|------------------------|-------------------------------------------------------------------------------|
| Capabilities drop      | Processes inside the container retain root privileges                         |
| Seccomp filter         | No restrictions on system calls that processes inside the container can issue |
| /proc masked paths     | `/proc/kcore`, `/proc/keys`, etc. are readable from inside the container      |
| /sys partial masking   | `/sys/firmware`, etc. are readable from inside the container                  |
| User namespace         | Root inside the container is the same as root on the host                     |
| cgroup resource limits | No CPU or memory resource limits                                              |
| OCI image management   | rootfs must be prepared in advance using debootstrap or similar tools         |

### Comparison with Docker

| Item                        | procshed | Docker   |
|-----------------------------|----------|----------|
| PID namespace               | yes      | yes      |
| Mount namespace             | yes      | yes      |
| UTS namespace               | yes      | yes      |
| IPC namespace               | yes      | yes      |
| Net namespace               | yes      | yes      |
| User namespace              | no       | optional |
| cgroup resource limits      | no       | yes      |
| Capabilities drop           | no       | yes      |
| Seccomp                     | no       | yes      |
| /proc masked paths          | no       | yes      |
| /sys partial masking        | no       | yes      |
| AppArmor / SELinux          | no       | optional |

procshed is intended for local use such as experimentation and development. It is not designed to defend against malicious processes or untrusted code execution.

## Influenced By

- [MINCS](https://github.com/mhiramat/mincs)
- [netnsplan](https://github.com/buty4649/netnsplan)
