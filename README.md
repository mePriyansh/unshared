# unshared

A container runtime built directly on Linux kernel primitives, and an inspector
for the isolation state of any running process.

**What it does today:** parses the command line for both verbs and prints the
parsed configuration. `run` then starts a second copy of itself as a hidden
`child` process and hands it everything after `run`; the child prints what it
received. It creates no namespaces yet, mounts nothing, and does not run your
command. Everything below marked `Not started` is not yet built.

`run` is a teaching implementation - it exists to show how a container is
assembled out of namespaces, an overlay filesystem, `pivot_root` and cgroups,
one visible step at a time. `inspect` is meant to be genuinely useful: a way to
answer "why did this container get OOMKilled" against a real process on a real
machine.

## Requirements

- Linux
- Go 1.26.5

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
binary through `/proc/self/exe` as a hidden `child` and hands it everything after
`run`. This is the whole of what `run` currently does:

```
$ unshared run --hostname box --memory 256M -- /bin/sh
After parse: {Rootfs:./rootfs Memory:256M Hostname:box Net:host Cpus:0.5 Pids:0 Command:[/bin/sh]}
[/proc/self/exe child --hostname box --memory 256M -- /bin/sh]
```

The second line is printed by the child: its own `os.Args`, element 0 first.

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
| A2 | Namespace creation | Give the process its own PID and UTS namespaces | In progress - step 1 of 5, the re-exec as `child` |
| A3 | Overlayfs rootfs | Add a mount namespace, then mount lower, upper, work and merged so writes land in the upper layer and leave the lower one untouched | Not started |
| A4 | `pivot_root` | Make the rootfs the process's `/`, with the old root unmounted rather than merely detached and the host filesystem unreachable | Not started |
| A5 | `/proc` remount | Make `ps`, `top` and `/proc/self` read container state instead of host state | Not started |
| A6 | cgroup v2 limits | Enforce `--memory`, `--cpus` and `--pids` - a memory hog under `--memory 50M` gets OOMKilled | Not started |
| A7 | Process exec and reap | Execute the command, propagate its exit code, leave no zombies | Not started |
| A8 | Cleanup on exit | Remove the cgroup and unmount the overlay, including on SIGINT | Not started |

`inspect` accepts its arguments today but reports nothing yet. Reading a
process's namespaces, cgroup limits and mounts is scheduled after Phase A.

## Licence

MIT. See [LICENSE](LICENSE).
