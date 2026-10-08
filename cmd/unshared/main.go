package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"
)

type Config struct {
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
		var cfg Config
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

		// 1. Build the list: os.Args from element 2 to the end, with child in front.
		var input []string
		input = append(input, "child")
		input = append(input, os.Args[2:]...)
		cmd := exec.Command("/proc/self/exe", input...)
		// Request new PID and UTS namespaces for the child
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWPID | syscall.CLONE_NEWUTS}
		// 2. Connect the three streams to the parent's own.
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		// 3. Run, which also waits.
		runErr := cmd.Run()
		// The child never started: cmd.ProcessState is empty, print the error to stderr, exit 1
		if cmd.ProcessState == nil {
			fmt.Fprintln(os.Stderr, "Child doesn't exist due to error:", runErr)
			os.Exit(1)
		}
		os.Exit(cmd.ProcessState.ExitCode())
		// exit with cmd.ProcessState.ExitCode(), printing nothing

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
		// use Getpid and then check if PID is 1 or not and if 1 then its correct
		childPid := os.Getpid()
		// Print error to stderr
		if childPid != 1 {
			fmt.Fprintln(os.Stderr, "Error: command will modify host's settings, need to use unshared run")
			// Exiting with 1 if it failed
			os.Exit(1)
		}

		// 1. Print its own os.Args, all of it
		fmt.Println(os.Args)
		// The flags: a copy of run's flag set, its flag lines, and the config they fill
		// Find -- in the child's os.Args
		// Parse from element 2 up to --, the same range as run, because child sits where run was
		// Print Child parses: ... followed by the parsed value and should be same as Parent's parse and any drift means there is issue

		var cfg Config
		childCmd := flag.NewFlagSet("child", flag.ExitOnError)
		childCmd.StringVar(&cfg.Rootfs, "rootfs", "./rootfs", "rootfs directory")
		childCmd.StringVar(&cfg.Memory, "memory", "256M", "memory limit")
		childCmd.Float64Var(&cfg.Cpus, "cpus", 0.5, "CPU limit")
		//pids — 0 means unlimited; skip writing pids.max when 0, because writing 0 means no processes at all
		childCmd.Int64Var(&cfg.Pids, "pids", 0, "max processes, 0 means unlimited")
		//hostname — empty means do not call sethostname; a new UTS namespace inherits a copy of the parent's hostname
		childCmd.StringVar(&cfg.Hostname, "hostname", "", "UTS hostname, empty leaves the host's")
		//net — host is the default CLONE_NEWNET, afterwards none will be default
		childCmd.StringVar(&cfg.Net, "net", "host", "network mode, host only till CLONE_NEWNET")
		dashIdx := slices.Index(os.Args, "--")

		cfg.Command = os.Args[dashIdx+1:]

		childCmd.Parse(os.Args[2:dashIdx])

		fmt.Printf("Child parses: %+v\n", cfg)

		// Print its own pid and uts links - what each points to
		pidValue, pidError := os.Readlink("/proc/self/ns/pid")
		if pidError == nil {
			fmt.Println(pidValue)
		} else {
			fmt.Fprintln(os.Stderr, "The child pid failed with error:", pidError)
		}

		utsValue, utsError := os.Readlink("/proc/self/ns/uts")
		if utsError == nil {
			fmt.Println(utsValue)
		} else {
			fmt.Fprintln(os.Stderr, "The child uts failed with error:", utsError)
		}
		// If cfg.Hostname is empty, skip all of this
		if cfg.Hostname != "" {
			// Set the hostname: cfg.Hostname converted to []byte.
			hostErr := unix.Sethostname([]byte(cfg.Hostname))
			// On error, print it to stderr and exit 1
			if hostErr != nil {
				fmt.Fprintln(os.Stderr, "Hostname was not set due to", hostErr)
				os.Exit(1)
			}
		}
		// Read the hostname back from the system and print it. On error, print it to stderr and exit 1
		hostReadValue, hostReadErr := os.Hostname()
		if hostReadErr != nil {
			fmt.Fprintln(os.Stderr, "Error:", hostReadErr)
			os.Exit(1)
		} else {
			fmt.Println("Child's Hostname:", hostReadValue)
		}
		// 1. Swap the child's program for cfg.Command: argv0 is element 0, argv is all of it, envv is the current environment.
		childSwapErr := unix.Exec(cfg.Command[0], cfg.Command, os.Environ())
		// 2. If that line ever returns, print the error and exit 1.
		if childSwapErr != nil {
			fmt.Fprintln(os.Stderr, childSwapErr, "caused the fail")
			os.Exit(1)
		}

	case "--help":
		usage(os.Stdout)

	default:
		fmt.Fprintf(os.Stderr, "Invalid command : %q\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(1)
	}
}
