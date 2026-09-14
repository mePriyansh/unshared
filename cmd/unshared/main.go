package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
)

type runConfig struct {
	Rootfs, Memory, Hostname, Net string
	Cpus                          float64
	Pids                          int64
	// Command will be filled from os.Args by hand unlike others being filed by flags
	Command []string
}

type inspectConfig struct {
	JSON, Watch bool
	PID         string
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "A runtime and inspect tool for containers")
	fmt.Fprintln(w, "Common Commands:")
	fmt.Fprintln(w, "   run		Create and run a new container from kernel primitives")
	fmt.Fprintln(w, "      unshared run [OPTIONS] -- COMMAND")
	fmt.Fprintln(w, "   inspect	Inspect the isolation state for a running process")
	fmt.Fprintln(w, "      unshared inspect PID [--json] [--watch]")
	fmt.Fprintln(w, "Flags of run available at: unshared run -h")
}

func main() {

	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Subcommand missing")
		usage(os.Stderr)
		os.Exit(1)
	}

	switch os.Args[1] {

	case "run":
		var cfg runConfig
		runCmd := flag.NewFlagSet("run", flag.ExitOnError)
		runCmd.StringVar(&cfg.Rootfs, "rootfs", "./rootfs", "rootfs directory")
		runCmd.StringVar(&cfg.Memory, "memory", "256M", "memory limit")
		runCmd.Float64Var(&cfg.Cpus, "cpus", 0.5, "CPU limit")
		//pids — 0 means unlimited; skip writing pids.max when 0, because writing 0 means no processes at all
		runCmd.Int64Var(&cfg.Pids, "pids", 0, "max processes, 0 means unlimited")
		//hostname — empty means do not call sethostname; a new UTS namespace inherits a copy of the parent's hostname
		runCmd.StringVar(&cfg.Hostname, "hostname", "", "UTS hostname, empty leaves the host's")
		//net — host is the default CLONE_NEWNET, afterwards none will be default
		runCmd.StringVar(&cfg.Net, "net", "host", "network mode, host only till CLONE_NEWNET")
		dashIdx := slices.Index(os.Args, "--")
		if dashIdx == -1 {
			fmt.Fprintf(os.Stderr, "No %q at all\n", "--")
			os.Exit(1)
		}

		cfg.Command = os.Args[dashIdx+1:]

		if len(cfg.Command) == 0 {
			fmt.Fprintln(os.Stderr, "Nothing follows --")
			os.Exit(1)
		}

		runCmd.Parse(os.Args[2:dashIdx])

		if len(runCmd.Args()) > 0 {
			fmt.Fprintf(os.Stderr, "%q can't be before -- \n", runCmd.Args()[0])
			os.Exit(1)
		}

		if cfg.Net == "none" {
			fmt.Fprintf(os.Stderr, "Used %q, Not implemented yet, will be done on sprint 3\n", cfg.Net)
			os.Exit(1)
		} else if cfg.Net != "host" {
			fmt.Fprintf(os.Stderr, "Unknown --net mode %q\n", cfg.Net)
			os.Exit(1)
		}

		fmt.Printf("After parse: %+v\n", cfg)

	case "inspect":
		var cfg inspectConfig
		inspectCmd := flag.NewFlagSet("inspect", flag.ExitOnError)
		inspectCmd.BoolVar(&cfg.JSON, "json", false, "output as JSON")
		inspectCmd.BoolVar(&cfg.Watch, "watch", false, "refresh once per second")
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "No PID given")
			os.Exit(1)
		}
		cfg.PID = os.Args[2]
		inspectCmd.Parse(os.Args[3:])

		fmt.Printf("After Parse: %+v \n", cfg)

	case "child":
		fmt.Fprintln(os.Stderr, "Child is internal. Please check README")
		os.Exit(1)

	case "--help":
		usage(os.Stdout)

	default:
		fmt.Fprintf(os.Stderr, "Invalid command : %q\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(1)
	}
}
