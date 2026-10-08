# unshared

A container runtime built directly on Linux kernel primitives, and an inspector
for the isolation state of any running process.

**What it does today:** parses the command line for both verbs and prints the
parsed configuration. `run` then starts a second copy of itself as a hidden
`child` process, in its own new PID and UTS namespaces, and hands it everything
after `run`. The child prints what it received, parses it with the same flags
as `run` and prints its own parsed configuration, then prints its own PID and UTS
namespace links, so they can be compared with the host's. If `--hostname` is
given, the child sets it inside its own UTS namespace and prints the name read
back from the system; the host's hostname is unchanged. The child refuses to run
unless it is PID 1 - the first process of the new PID namespace that only `run`
creates - so `unshared child` typed by hand exits with an error instead of acting
on the host. Last, the child replaces itself with your command, so the command
runs as PID 1 with that hostname, and `unshared` exits with your command's exit
code. `run` needs root for now. It mounts nothing
yet, so the command still sees the host's filesystem. Everything below marked
`Not started` is not yet built.

`run` is a teaching implementation - it exists to show how a container is
assembled out of namespaces, an overlay filesystem, `pivot_root` and cgroups,
one visible step at a time. `inspect` is meant to be genuinely useful: a way to
answer "why did this container get OOMKilled" against a real process on a real
machine.

## Requirements

- Linux
- Go 1.26.5
- root, for now - creating PID and UTS namespaces needs privilege. Running
  without root is planned, through a user namespace

## Build

```
go build -o unshared ./cmd/unshared
```

Run the binary directly rather than through `go run`: `go run` prints a failed
program's exit status as text and then exits 1 itself, so it cannot be used to
check what `unshared` returns.

## Usage

```
unshared run [OPTIONS] -- COMMAND
    --rootfs PATH        rootfs directory      (default ./rootfs)
    --memory SIZE        memory limit          (256M)
    --cpus FLOAT         CPU limit             (0.5)
    --pids N             max processes         (0 means unlimited)
    --hostname NAME      UTS hostname          (default: inherits the host's)
    --net {none,host}    network mode          (host)

unshared inspect PID [--json] [--watch]
```

Today `inspect` stops after parsing. `run` parses, then re-executes its own
binary through `/proc/self/exe` as a hidden `child`, in new PID and UTS
namespaces, and hands it everything after `run`. This is the whole of what `run`
currently does:

```
$ sudo unshared run --hostname box --memory 256M -- /bin/sh
After parse: {Rootfs:./rootfs Memory:256M Hostname:box Net:host Cpus:0.5 Pids:0 Command:[/bin/sh]}
[/proc/self/exe child --hostname box --memory 256M -- /bin/sh]
Child parses: {Rootfs:./rootfs Memory:256M Hostname:box Net:host Cpus:0.5 Pids:0 Command:[/bin/sh]}
pid:[4026533513]
uts:[4026533512]
Child's Hostname: box
sh-5.3# hostname
box
sh-5.3# echo $$
1
sh-5.3# exit
```

Everything after the first line is printed by the child: its own `os.Args`,
element 0 first; its own parse of them, which should match the parent's
`After parse:` line exactly - a difference would mean the child's copy of the
flags has drifted from `run`'s; its two namespace links; and its hostname, read
back from the system after it set it. Compare the links with `ls -l /proc/self/ns/`
on the host - a different number means a different namespace. The numbers change
on every run. Then the child becomes your command: the `sh` prompt is `/bin/sh`,
running as PID 1 inside the new namespaces. Run `hostname` on the host before and
after: it prints the same name both times.

Without root, the kernel refuses to create the namespaces and the child never
starts:

```
$ unshared run --hostname box -- /bin/sh
After parse: {Rootfs:./rootfs Memory:256M Hostname:box Net:host Cpus:0.5 Pids:0 Command:[/bin/sh]}
Command finished with error: fork/exec /proc/self/exe: operation not permitted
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
| A2 | Namespace creation | Give the process its own PID and UTS namespaces | In progress - as root: your command runs as PID 1 in its own PID and UTS namespaces, with its own hostname, and its exit code comes back out through `unshared`. Running without root is still open |
| A3 | Overlayfs rootfs | Add a mount namespace, then mount lower, upper, work and merged so writes land in the upper layer and leave the lower one untouched | Not started |
| A4 | `pivot_root` | Make the rootfs the process's `/`, with the old root unmounted rather than merely detached and the host filesystem unreachable | Not started |
| A5 | `/proc` remount | Make `ps`, `top` and `/proc/self` read container state instead of host state | Not started |
| A6 | cgroup v2 limits | Enforce `--memory`, `--cpus` and `--pids` - a memory hog under `--memory 50M` gets OOMKilled | Not started |
| A7 | Process exec and reap | Leave no zombies - the exec and the exit code already landed in A2 | Not started |
| A8 | Cleanup on exit | Remove the cgroup and unmount the overlay, including on SIGINT | Not started |

`inspect` accepts its arguments today but reports nothing yet. Reading a
process's namespaces, cgroup limits and mounts is scheduled after Phase A.

## Licence

MIT. See [LICENSE](LICENSE).
