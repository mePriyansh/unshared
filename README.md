# unshared

A container runtime built directly on Linux kernel primitives, and an inspector
for the isolation state of any running process.

**What it does today:** `run` parses its flags, then starts a second copy of
itself as a hidden `child` process, in its own new PID and UTS namespaces, and
hands it everything after `run`. The child parses the same flags, sets
`--hostname` inside its own UTS namespace - the host's hostname is unchanged -
and then replaces itself with your command, which runs as PID 1. Before the
child starts, the parent creates a cgroup v2 folder for the run and writes
`--memory`, `--pids` and `--cpus` into it; the child joins that cgroup before it
becomes your command, so the command and everything it starts run under those
limits from their first instruction. When the command ends, the parent removes
the cgroup and the per-run `./unshared-<PID>/` directory, and exits with your
command's exit code. The child refuses to run
unless it is PID 1 - the first process of the new PID namespace that only `run`
creates - so `unshared child` typed by hand exits with an error instead of acting
on the host. Without root, the child also gets its own user namespace, where it is
root - mapped to your own uid outside - so `run` needs no `sudo`. Each run gets its
own mount namespace (`CLONE_NEWNS`) and mounts an OverlayFS whose lower layer is
`--rootfs` (default `./rootfs`), with changes landing in a per-run upper layer inside
`./unshared-<PID>/`, switches `/` to that overlay with `pivot_root` while mounting
a fresh container-scoped `/proc`, and unmounts the old host root so the host filesystem
is unreachable and `ps`/`top`/`/proc/self` show container processes only. `inspect` parses
its arguments, prints them and stops.

`run` is a teaching implementation - it exists to show how a container is
assembled out of namespaces, an overlay filesystem, `pivot_root`, `/proc` and cgroups,
one visible step at a time. `inspect` is meant to be genuinely useful: a way to
answer "why did this container get OOMKilled" against a real process on a real
machine. Not hardened or intended for production use.

## Requirements

- Linux
- Go 1.26.5
- no root needed - without it, `run` adds a user namespace (see Running without root)
- cgroup v2, mounted at `/sys/fs/cgroup`. As root, the `memory`, `cpu` and `pids`
  controllers enabled for child cgroups; without root, systemd's per-user branch,
  `user@<uid>.service`, with those controllers delegated to you

## Build

```
go build -o unshared ./cmd/unshared
```

Run the binary directly rather than through `go run`: `go run` prints a failed
program's exit status as text and then exits 1 itself, so it cannot be used to
check what `unshared` returns.

### Rootfs

`unshared run` defaults `--rootfs` to `./rootfs` (gitignored). Populate it with an
unpacked Alpine root filesystem before your first run — either via Docker:

```
mkdir -p rootfs && docker export $(docker create alpine) | tar -x -C ./rootfs
```

or by downloading and unpacking an Alpine minirootfs tarball into `./rootfs`.

## Usage

```
unshared run [OPTIONS] -- COMMAND
    --rootfs PATH        rootfs directory      (default ./rootfs)
    --memory SIZE        memory limit          (256M)
    --cpus FLOAT         CPU limit             (0.5)
    --pids N             max processes         (0 means unlimited)
    --hostname NAME      UTS hostname          (default: inherits the host's)
    --net {none,host}    network mode          (host)
    --init               run an init as PID 1 that reaps orphans (off)

unshared inspect PID [--json] [--watch]
```

`unshared --help` lists the verbs; `unshared run -h` lists `run`'s flags. Both print
on stdout and exit 0.

Today `inspect` stops after parsing. `run` re-executes its own binary through
`/proc/self/exe` as a hidden `child`, in new PID and UTS namespaces, and the child
becomes your command. This is what `run` currently does:

```
$ unshared run --hostname box -- /bin/sh
/ # hostname
box
/ # echo $$
1
/ # exit 3
$ echo $?
3
```

`/bin/sh` runs as PID 1 inside the Alpine rootfs and new namespaces, with its own
hostname and `/proc` view. `hostname` on the host prints the same name before and after.
`readlink /proc/self/ns/pid` inside and on the host prints different numbers -
different namespaces. `unshared` exits with the command's own exit code.

### Running without root

Run as root, `unshared` creates the namespaces directly. Run as anyone else, the
kernel would refuse - so `run` adds a user namespace to the same clone. The kernel
creates it first, and inside it the child holds the privilege to create the PID and
UTS namespaces it owns. Before the child runs, its uid and gid maps are written: 0
inside is your own uid and gid outside, one id each.

```
$ unshared run -- /bin/sh -c 'id -u; cat /proc/self/uid_map'
0
         0       1000          1
```

Inside, your command is root: `id -u` prints 0 and `--hostname` works. Outside, it
is you - the host's `ps` shows your user, never root. A host file owned by real root
has no line in the map, so inside it shows as owned by `nobody`, 65534.

### The overlay rootfs

Each run receives its own mount namespace (`CLONE_NEWNS`) and mounts an OverlayFS
whose lower layer is `--rootfs` (default `./rootfs`). The parent checks that `--rootfs`
exists and is a directory before creating any cgroup or filesystem resources. The parent
creates a private run folder `./unshared-<PID>/`; before creating or mounting the
overlay, the child recursively marks `/` private (`unix.Mount("", "/", "",
unix.MS_PRIVATE|unix.MS_REC, "")`) so mounts never propagate back to the host and
`pivot_root` works even when run as root (`sudo`) on systemd hosts where `/` starts
`MS_SHARED`. The child then creates `upper`, `work`, and `merged` inside `./unshared-<PID>/`
and mounts the overlay at `./unshared-<PID>/merged`:

*   **Copy-on-write:** Writes to `./unshared-<PID>/merged` land in `upper/`, leaving
    `./rootfs` completely clean and read-only across concurrent runs.
*   **Whiteouts on delete:** Deleting a file through `merged` does not touch `./rootfs`;
    the Linux kernel creates a character device with major/minor `0, 0` in `upper/`
    to mask the file.
*   **Host isolation:** Because the mount occurs inside the child's private mount
    namespace, the host never sees the overlay mount in `/proc/self/mountinfo`.
*   **Cleanup on exit:** When the child ends (normally or via Ctrl-C), the kernel
    destroys its private mount namespace and unmounts the overlay automatically. The
    parent then walks `./unshared-<PID>/` to set directory permissions to `0755`
    (OverlayFS creates `work/work` with mode `0000`, which would otherwise fail
    recursive removal once non-empty) and removes `./unshared-<PID>/` recursively.

### Switching `/` with `pivot_root`

After mounting the overlay at `merged`, the child makes that overlay the container's
`/` and removes the host filesystem from its mount namespace before starting the
command:

1. Creates `old_root` inside `merged` (lands in `upper/`, leaving `./rootfs` untouched).
2. Calls `unix.PivotRoot(merged, merged+"/old_root")`, swapping `merged` onto `/` and
   moving the old host root mount onto `/old_root`.
3. Sets a standard container `PATH` (`/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`)
   so bare commands resolve inside Alpine even when the host `PATH` omits `/bin`, then
   runs `os.Chdir("/")` to move its working directory off `/old_root`.
4. Mounts a fresh `proc` filesystem at `/proc` (`unix.Mount("proc", "/proc", "proc", 0, "")`)
   while `/old_root/proc` is still in the mount namespace — in rootless `CLONE_NEWUSER`, the
   kernel's `mount_too_revealing()` check returns `EPERM` if `/old_root` has already been
   detached before mounting `/proc`.
5. Unmounts `/old_root` with `unix.MNT_DETACH` (detaching all stacked host submounts
   marked `MNT_LOCKED` inside the user namespace as one subtree) and removes the
   empty `/old_root` directory with `unix.Rmdir`.

Inside the container, `/` is Alpine, host paths like `/home/<user>` are unreachable,
`/proc` reads only the container's PID namespace (`ps`, `top`, and `/proc/self/status`
show container processes starting at PID 1 while host `ps` and `/proc/self/mountinfo` stay
untouched), and container `/proc/self/mountinfo` shows `/` (`overlay`) and `/proc` (`proc`).

```
$ unshared run -- sh -c 'ps; true'
PID   USER     TIME  COMMAND
    1 root      0:00 sh -c ps; true
    6 root      0:00 ps
```

Note: `./rootfs/dev` has no `/dev` device nodes (for memory-limit testing without `/dev/zero`,
use an in-memory command such as `awk`).

### Limits

`run` makes one cgroup per run, `unshared-<PID>`, named after its own PID: as root
under `/sys/fs/cgroup`; without root under
`/sys/fs/cgroup/user.slice/user-<uid>.slice/user@<uid>.service`, the branch systemd
delegates to you. The kernel enforces the limits; `unshared` only writes them:

| Flag | File | Written as |
|---|---|---|
| `--memory 50M` | `memory.max` | `50M` - the kernel stores it in bytes, `52428800` |
| | `memory.swap.max` | `0` - always, so a process at its memory limit is killed instead of being pushed into swap |
| `--pids 10` | `pids.max` | `10`; with `--pids 0` the file is left at `max`, no limit |
| `--cpus 0.5` | `cpu.max` | `50000 100000` - 50 ms of CPU in every 100 ms window |

```
$ unshared run --memory 50M -- /bin/sh
/ # awk 'BEGIN{s="a"; while(1) s=s s}'
Killed
```

and from the host, the cgroup's `memory.events` shows `oom_kill 1`. Under
`--pids 10`, once ten processes are running inside, the next fails with `fork:
Resource temporarily unavailable`; under `--cpus 0.5`, a busy loop shows about
50% of one CPU in `top`.

Without `memory.swap.max` at `0`, `memory.max` caps RAM only: a memory hog under
`--memory 50M` held 50 MiB of RAM and pushed over 5 GiB into swap without ever
being killed.

If writing any limit fails, `run` prints the error, removes the cgroup and exits 1
without starting your command - it never runs with a limit missing.

Ctrl-C while your command runs: `run` takes the interrupt itself instead of dying of
it, kills the command with SIGKILL - your command is PID 1 inside, and PID 1 ignores a
SIGINT it has no handler for - removes the cgroup and `./unshared-<PID>/`, and exits
130, as a shell does. An interactive shell inside takes Ctrl-C at its own prompt and
carries on. If removing the cgroup or overlay folder fails after your command has ended,
`run` prints how to remove it by hand and still exits with your command's code.

Ctrl-C during setup - after the cgroup folder exists but before your command starts -
ends the same way: `run` takes the interrupt from before it creates its first folder,
never starts your command, removes the cgroup and `./unshared-<PID>/`, and exits 130.
If the child cannot be started at all - for example, the kernel refuses a new namespace
because a limit is reached - `run` prints why, removes both folders and exits 1.

### Zombies inside the container, and `--init`

By default your command is PID 1 inside the container, so collecting the exit
status of processes orphaned inside it - reaping them - is your command's job,
not `unshared`'s. A shell does it. Most programs do not:

```
$ unshared run -- /bin/sh -c 'sleep 1 & exec sleep 30'
```

After a second, the host's `ps` shows the finished `sleep 1` as `Z`,
`<defunct>`, under the container's PID 1, `sleep 30`, for the rest of the run.
It goes only when PID 1 exits and the kernel ends the namespace. A long-running
PID 1 that never reaps would collect zombies for its whole life, each holding a
PID - under `--pids` they count against the limit. `unshared` itself is reaped
correctly: no zombie is ever left on the host.

`--init` closes the gap, as `tini` and `docker --init` do. `unshared`'s own child
stays PID 1 instead of becoming your command: it starts the command beneath it,
then waits in a loop for *any* child to die - `wait4` with a PID of -1 - so every
orphan handed to PID 1 is collected the moment it dies. When the child that dies
is your command, the init exits with your command's exit code.

```
$ unshared run --init -- /bin/sh -c '(sleep 1 &); exec sleep 30'
```

leaves no `Z` in the host's `ps`. Under `--init` your command is not PID 1 -
`echo $$` prints a small number above 1, because the Go runtime's threads take the
first PIDs. Not handled yet: forwarding signals to the command, which `tini` also
does, and a command killed by a signal - `unshared` then exits 255 rather than the
shell's 128 plus the signal number.

### Finding your command

A bare name like `sleep` is searched for in `$PATH`, the way a shell does, by the child
just before it becomes your command - so once the container has its own filesystem, the
search runs in that filesystem, not the host's. A name with a `/` is used as it is. A
name found nowhere exits 127, the shell's "command not found":

```
$ unshared run -- nosuchprog
Full path was not resolved due to exec: "nosuchprog": executable file not found in $PATH
$ echo $?
127
```

### `--` is required

Everything before `--` belongs to `unshared`; everything after it is the command
to run inside the container. Without a separator, `unshared run /bin/sh -l` is
ambiguous - `-l` could be a flag for `unshared` or an argument for `/bin/sh`, and
Go's `flag` package would try to consume it. Making the separator mandatory
removes that ambiguity, and it cannot be added later without breaking the CLI.

A stray word before `--` is rejected by name rather than ignored. This is not
cosmetic: `flag` stops parsing at the first non-flag argument, so
`unshared run foo --hostname box -- /bin/sh` would otherwise drop `--hostname`
silently and exit 0.

### `--net`

Only `host` is accepted. `none` is rejected with a message saying it lands in
sprint 3, rather than accepted as a silent no-op - an interface that takes a
value and does nothing with it is lying about what it does.

## Status

`run` is built one component at a time. Nothing below is claimed to work until
its row reads Done.

| # | Component | What it will do | Status |
|---|---|---|---|
| A1 | CLI skeleton | Parse both verbs, their flags, and the command after `--` | **Done** |
| A2 | Namespace creation | Give the process its own PID and UTS namespaces | **Done, with or without root** - your command runs as PID 1 in its own PID and UTS namespaces, with its own hostname, and its exit code comes back out through `unshared`. Without root, a user namespace too: root inside, your own uid outside |
| A3 | Overlayfs rootfs | Add a mount namespace, then mount lower, upper, work and merged so writes land in the upper layer and leave the lower one untouched | **Done** - each run mounts an OverlayFS at `./unshared-<PID>/merged` in its own mount namespace; writes land in upper, deletes leave a `0, 0` whiteout, lowerdir stays clean |
| A4 | `pivot_root` | Make the rootfs the process's `/`, with the old root unmounted and the host filesystem unreachable | **Done** - child pivots `merged` to `/`, sets container `PATH`, `chdir("/")`, unmounts `/old_root` with `MNT_DETACH` (stacked `MNT_LOCKED` host submounts), and removes `/old_root`; host `mountinfo` shows only `/` (`overlay`). `MNT_DETACH` removes the whole old root tree, with all host mounts under it, from the container's mount tree when the call returns; the kernel frees each filesystem when the last reference to it goes |
| A5 | `/proc` remount | Make `ps`, `top` and `/proc/self` read container state instead of host state | **Done** - child mounts `proc` on `/proc` after `os.Chdir("/")` and before `unix.Unmount("/old_root", unix.MNT_DETACH)` so rootless `CLONE_NEWUSER` sees `/old_root/proc`; `ps`, `top`, `/proc/self`, and `mountinfo` show container state only, host stays untouched, and kernel tears down `/proc` with `CLONE_NEWNS` on exit |
| A6 | cgroup v2 limits | Enforce `--memory`, `--cpus` and `--pids` - a memory hog under `--memory 50M` gets OOMKilled | **Done** - see Limits |
| A7 | Process exec and reap | Leave no zombies - the exec and the exit code already landed in A2 | **Done** - `unshared` reaps its own child and exit codes come through; with `--init`, orphans inside the container are reaped too. Without it, reaping is the command's job |
| A8 | Cleanup on exit | Remove the cgroup and unmount the overlay, including on SIGINT | **Done** - cgroup removed on normal exit, limit-write failure, a failed start (exits 1), and Ctrl-C at any point, including during setup (exits 130); overlay mount tears down with the child's private mount namespace, and `./unshared-<PID>/` is cleaned up recursively on exit (setting `0755` on directories first so `0000` `work/work` deletes cleanly) |

`inspect` accepts its arguments today but reports nothing yet. Reading a
process's namespaces, cgroup limits and mounts is scheduled after Phase A.

## Licence

MIT. See [LICENSE](LICENSE).
