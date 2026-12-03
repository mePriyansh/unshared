package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

type Config struct {
	Rootfs, Memory, Hostname, Net, CgPath, OverlayPath string
	Cpus                                               float64
	Pids                                               int64
	// Init with bool type needed
	Init bool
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
		// init flag to be added
		runCmd.BoolVar(&cfg.Init, "init", false, "clear orphan process")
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
		// search in range in case of --, args after run upto --, without -- all the args after run and -h  after -- belong to command
		var helpVal []string
		if dashIdx == -1 {
			helpVal = os.Args[2:]
		} else {
			helpVal = os.Args[2:dashIdx]
		}
		// check whether -h or --help is in range
		if slices.Index(helpVal, "-h") != -1 || slices.Index(helpVal, "--help") != -1 {
			// if found: send the flag set's output to stdout
			runCmd.SetOutput(os.Stdout)
			// parse range from line 1 so flag set prints and exit 0
			runCmd.Parse(helpVal)
		}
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

		// check if cfg.Rootfs exists
		rootVal, rootErr := os.Stat(cfg.Rootfs)
		// if error then print error to stderr naming cfg.Rootfs and exit
		if rootErr != nil {
			fmt.Fprintln(os.Stderr, "Rootfs doesn't exist, Error:", rootErr)
			os.Exit(1)
		}
		if !rootVal.IsDir() {
			fmt.Fprintln(os.Stderr, "Error in Rootfs:", cfg.Rootfs)
			os.Exit(1)
		}
		// Get parent's PID
		pPid := os.Getpid()
		// Get the parent's uid and gid
		pUid := os.Getuid()
		pGid := os.Getgid()
		// update the cgpath to new one if without root
		// Build the path from the parent's ID: /sys/fs/cgroup/unshared-<parent PID>
		var cgPath string
		if pUid == 0 {
			cgPath = fmt.Sprint("/sys/fs/cgroup/unshared-", pPid)
		} else {
			cgPath = fmt.Sprintf("/sys/fs/cgroup/user.slice/user-%d.slice/user@%d.service/unshared-%d", pUid, pUid, pPid)
		}
		// Build the path from PID: ./unshared-<PID>
		overlayPath := fmt.Sprint("./unshared-", pPid)

		// 1. Build the list: os.Args from element 2 to the end, with child in front.
		var input []string
		input = append(input, "child")
		// Append flag name then flag path
		input = append(input, "--cg-path")
		input = append(input, cgPath)
		// Add overlay path and path to child's args
		input = append(input, "--overlay-path")
		input = append(input, overlayPath)

		input = append(input, os.Args[2:]...)
		cmd := exec.Command("/proc/self/exe", input...)
		// Request new PID and UTS namespaces for the child
		// Request a new Mount Namespace for child as well
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWPID | syscall.CLONE_NEWUTS | syscall.CLONE_NEWNS}
		// check if rootless then add User namespace else continue with same
		if pUid != 0 {
			cmd.SysProcAttr.Cloneflags |= syscall.CLONE_NEWUSER
			cmd.SysProcAttr.UidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: pUid, Size: 1}}
			cmd.SysProcAttr.GidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: pGid, Size: 1}}
		}
		// map uid and gid
		// 2. Connect the three streams to the parent's own.
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr

		// make channel with one slot for SIGINT
		ch := make(chan os.Signal, 1)
		// ask the Go runtime to put SIGINT into ch instead of exiting
		signal.Notify(ch, os.Interrupt)
		// create one more one-slot channel for CtrlC happened
		happenCh := make(chan bool, 1)
		// create one more one-slot channel for waiting for child
		waitCh := make(chan bool, 1)
		// goroutine waits on channel for ctrl+C to come
		go func() {
			<-ch
			// send the second channel here
			happenCh <- true
			// wait channel to receive waiting signal
			<-waitCh
			cmd.Process.Kill()
		}()

		// Create the folder which will consist of cgroup.procs
		folderErr := os.Mkdir(cgPath, 0755)
		// if error then exit with error 1 and the reason why folder was not created
		if folderErr != nil {
			fmt.Fprintln(os.Stderr, "Folder was not created due to following error:", folderErr)
			os.Exit(1)
		}

		// write the cfg.Memory value to memory.max
		memErr := os.WriteFile(cgPath+"/memory.max", []byte(cfg.Memory), 0644)
		// if error print the error and exit with 1
		if memErr != nil {
			fmt.Fprintln(os.Stderr, "Memory max value writing failed due to:", memErr)
			// delete the folder if error is there
			os.Remove(cgPath)
			os.Exit(1)
		}

		// write 0 to memory.swap.max
		memMaxErr := os.WriteFile(cgPath+"/memory.swap.max", []byte("0"), 0644)
		// if error print error and remove folder and exit 1
		if memMaxErr != nil {
			fmt.Fprintln(os.Stderr, "Memory Swap Max writing failed due to:", memMaxErr)
			os.Remove(cgPath)
			os.Exit(1)
		}

		// check if the pid value != 0
		if cfg.Pids != 0 {
			// convert the value of pid from int64 to string to []byte
			pidByte := []byte(strconv.FormatInt(cfg.Pids, 10))
			// then update pids.max to pid value
			pidErr := os.WriteFile(cgPath+"/pids.max", pidByte, 0644)
			// for error print the error and exit with 1
			if pidErr != nil {
				fmt.Fprintln(os.Stderr, "Pids max value failed due to:", pidErr)
				// delete the folder if error is there
				os.Remove(cgPath)
				os.Exit(1)
			}
		}

		// declare windows constant
		const cpuWindow = 100000
		// get the cpus value and convert it to budget 0.5*100000
		cpuBudget := cfg.Cpus * cpuWindow
		// covert the float value to int to string
		cpuVal := int(cpuBudget)
		// get budget and windows and both  (budget windows)
		budWin := strconv.Itoa(cpuVal) + " " + strconv.Itoa(cpuWindow)
		// covert string to []byte
		budWinByte := []byte(budWin)
		// write byte into path
		cpuErr := os.WriteFile(cgPath+"/cpu.max", budWinByte, 0644)
		// if error print the error and exit with 1
		if cpuErr != nil {
			fmt.Fprintln(os.Stderr, "CPU max value failed due to:", cpuErr)
			// delete the folder if error is there
			os.Remove(cgPath)
			os.Exit(1)
		}

		// make the folder
		overFolderErr := os.Mkdir(overlayPath, 0755)
		// if it fails then remove cgroup folder and print the error and exit 1
		if overFolderErr != nil {
			os.Remove(cgPath)
			fmt.Fprintln(os.Stderr, "Overlay folder creation failed due to:", overFolderErr)
			os.Exit(1)
		}

		// look at happenCh without waiting - select with default
		select {
		case <-happenCh:
			// if set: remove the cgroup folder, if error then print error and cleanup hint
			cgRemErr := unix.Rmdir(cgPath)
			if cgRemErr != nil {
				fmt.Fprintln(os.Stderr, "Cgroup removal failed after Ctrl-C:", cgRemErr, "Please try with rmdir", cgPath)
			}
			// remove the run folder , if error then print the error and cleanup hint
			overRemErr := unix.Rmdir(overlayPath)
			if overRemErr != nil {
				fmt.Fprintln(os.Stderr, "OverlayPath removal failed after Ctrl-C:", overRemErr, "Please try with rmdir", overlayPath)
			}
			// exit 130
			os.Exit(130)
		// default carry on to start
		default:
		}
		// Split run into 2 parts
		startErr := cmd.Start()
		// if start fails: remove the cgroup folder - single-folder removal
		if startErr != nil {
			fmt.Fprintln(os.Stderr, "Child start failed", startErr)
			cgRemErr := unix.Rmdir("cgPath")
			if cgRemErr != nil {
				fmt.Fprintln(os.Stderr, "Cgroup removal failed before child exist", cgRemErr, "Please try with rmdir cgPath")
			}
			// if start fail: remove overlayPath folder
			overRemErr := unix.Rmdir("overlayPath")
			if overRemErr != nil {
				fmt.Fprintln(os.Stderr, "Overlay Path removal failed before child exist", overRemErr, "Please try with rmdir overlayPath")
			}
			os.Exit(1)
		}
		// send child exist message on new channel
		waitCh <- true
		// wait for child with Wait
		cmd.Wait()

		// delete the folder after run
		removeErr := os.Remove(cgPath)
		if removeErr != nil {
			fmt.Fprintln(os.Stderr, "folder removal failed due to ", removeErr, "error. Please use rmdir", cgPath)
		}
		// 1. call directory-tree traversal starting at overlayPath with a callback taking (path, d, err) and returning error
		walkDirErr := filepath.WalkDir(overlayPath, func(path string, d fs.DirEntry, err error) error {
			// 2. inside callback: if incoming err is non-nil, return err
			if err != nil {
				return err
			}
			// 3. inside callback: if entry d is a directory, change path's permissions to 0755
			if d.IsDir() {
				dirErr := os.Chmod(path, 0755)
				// if error then stderr and print the error
				if dirErr != nil {
					fmt.Fprintln(os.Stderr, "Can't change the path permission:", dirErr)
				}
			}
			// 4. inside callback: return nil to keep traversing
			return nil
		})
		// 5. after traversal: if traversal returned an error, print it to stderr (no exit; fall through to os.RemoveAll)
		if walkDirErr != nil {
			fmt.Fprintln(os.Stderr, "Can't go through the path:", walkDirErr)
		}

		// delete overlayPath and everything inside it
		allRemErr := os.RemoveAll(overlayPath)
		// if error then print the error and manual cleanup hint to stderr, no need to exit as next are exits only
		if allRemErr != nil {
			fmt.Fprintln(os.Stderr, "Error in cleanup due to", allRemErr, "Please try rm -rf", overlayPath)
		}

		// exit for ctrl+c with code 130
		select {
		case <-happenCh:
			os.Exit(130)
		default:
		}

		// exit with cmd.ProcessState.ExitCode(), printing nothing
		os.Exit(cmd.ProcessState.ExitCode())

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

		// The flags: a copy of run's flag set, its flag lines, and the config they fill
		var cfg Config
		childCmd := flag.NewFlagSet("child", flag.ExitOnError)
		// Init flag to be added
		childCmd.BoolVar(&cfg.Init, "init", false, "clear orphan process")
		childCmd.StringVar(&cfg.Rootfs, "rootfs", "./rootfs", "rootfs directory")
		childCmd.StringVar(&cfg.Memory, "memory", "256M", "memory limit")
		childCmd.Float64Var(&cfg.Cpus, "cpus", 0.5, "CPU limit")
		//pids — 0 means unlimited; skip writing pids.max when 0, because writing 0 means no processes at all
		childCmd.Int64Var(&cfg.Pids, "pids", 0, "max processes, 0 means unlimited")
		//hostname — empty means do not call sethostname; a new UTS namespace inherits a copy of the parent's hostname
		childCmd.StringVar(&cfg.Hostname, "hostname", "", "UTS hostname, empty leaves the host's")
		// cg-path to get the flag path from the parent
		childCmd.StringVar(&cfg.CgPath, "cg-path", "", "cgroup path, empty means limit not defined")
		// overlay-path to get the path of overlay
		childCmd.StringVar(&cfg.OverlayPath, "overlay-path", "", "overlay path")
		//net — host is the default CLONE_NEWNET, afterwards none will be default
		childCmd.StringVar(&cfg.Net, "net", "host", "network mode, host only till CLONE_NEWNET")
		// Find -- in the child's os.Args
		dashIdx := slices.Index(os.Args, "--")
		cfg.Command = os.Args[dashIdx+1:]
		// Parse from element 2 up to --, the same range as run, because child sits where run was
		childCmd.Parse(os.Args[2:dashIdx])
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
		// write 1 into folder's(CgPath) cgroup.procs
		cgErr := os.WriteFile(cfg.CgPath+"/cgroup.procs", []byte("1"), 0644)
		// error then print and exit 1
		if cgErr != nil {
			fmt.Fprintln(os.Stderr, "cgroup.procs was not updated due to:", cgErr)
			os.Exit(1)
		}

		// recursively switch / propagation to private
		propErr := unix.Mount("", "/", "", unix.MS_PRIVATE|unix.MS_REC, "")
		// on error print to stderr and exit 1
		if propErr != nil {
			fmt.Fprintln(os.Stderr, "Error in changing propagation:", propErr)
			os.Exit(1)
		}

		// make upper, work, merged folder inside cfg.OverlayPath with 0755; if error, print to stderr, exit 1
		upperErr := os.Mkdir(cfg.OverlayPath+"/upper", 0755)
		if upperErr != nil {
			fmt.Fprintln(os.Stderr, "Upper folder creation failed due to:", upperErr)
			os.Exit(1)
		}
		workErr := os.Mkdir(cfg.OverlayPath+"/work", 0755)
		if workErr != nil {
			fmt.Fprintln(os.Stderr, "Work folder creation failed due to:", workErr)
			os.Exit(1)
		}
		mergeErr := os.Mkdir(cfg.OverlayPath+"/merged", 0755)
		if mergeErr != nil {
			fmt.Fprintln(os.Stderr, "Merged folder creation failed due to:", mergeErr)
			os.Exit(1)
		}
		// Add the overlay options strings
		overlayStr := "lowerdir=" + cfg.Rootfs + ",upperdir=" + cfg.OverlayPath + "/upper,workdir=" + cfg.OverlayPath + "/work"
		// call the mount with mapped params
		mountErr := unix.Mount("overlay", cfg.OverlayPath+"/merged", "overlay", 0, overlayStr)
		// if error the print the error and exit 1
		if mountErr != nil {
			fmt.Fprintln(os.Stderr, "Mounting failed due to:", mountErr)
			os.Exit(1)
		}
		// make old_root folder inside /merged with 0755 perms if error print to stderr and exit 1
		rootErr := os.Mkdir(cfg.OverlayPath+"/merged/old_root", 0755)
		if rootErr != nil {
			fmt.Fprintln(os.Stderr, "Old root directory creation error:", rootErr)
			os.Exit(1)
		}
		// call root-pivot operation with two paths and capture error
		pivotErr := unix.PivotRoot(cfg.OverlayPath+"/merged", cfg.OverlayPath+"/merged/old_root")
		// if error then stderr and print and exit 1
		if pivotErr != nil {
			fmt.Fprintln(os.Stderr, "Pivot of root directory failed:", pivotErr)
			os.Exit(1)
		}

		// set PATH to /usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
		pathErr := os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
		// if error then stderr and print error and exit 1
		if pathErr != nil {
			fmt.Fprintln(os.Stderr, "Error in setting up the path:", pathErr)
			os.Exit(1)
		}

		// change the working directory to / which was originally merged
		dirErr := os.Chdir("/")
		// if error the stderr and print error and exit 1
		if dirErr != nil {
			fmt.Fprintln(os.Stderr, "Current working directory was not changed:", dirErr)
			os.Exit(1)
		}

		procErr := unix.Mount("proc", "/proc", "proc", 0, "")
		// if error then stderr and print error and exit 1
		if procErr != nil {
			fmt.Fprintln(os.Stderr, "Error in mounting proc:", procErr)
			os.Exit(1)
		}

		// unmount the old_root
		unmountErr := unix.Unmount("/old_root", unix.MNT_DETACH)
		// if error then stderr and print error and exit 1
		if unmountErr != nil {
			fmt.Fprintln(os.Stderr, "Unmounting failed due to:", unmountErr)
			os.Exit(1)
		}

		// delete the unmounted old_root folder
		rmDirErr := unix.Rmdir("/old_root")
		// if error the stderr and print error and exit 1
		if rmDirErr != nil {
			fmt.Fprintln(os.Stderr, "Old root directory removal error:", rmDirErr)
			os.Exit(1)
		}

		// check if the init flag exist or not
		if cfg.Init {
			// build the command from cfg.Command: the program, then its arguments;
			cmd := exec.Command(cfg.Command[0], cfg.Command[1:]...)
			// connect the three streams;
			cmd.Stdin = os.Stdin
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			// Swap Run for Start, if Start fails then command never started
			initErr := cmd.Start()
			if initErr != nil {
				fmt.Fprintln(os.Stderr, "Start failed due to error:", initErr)
				os.Exit(1)
			}
			// Keep command's PID
			commandPid := cmd.Process.Pid
			// create loop that goes on unless stopped by something
			// define a variable to hold WaitStatus
			var waitValue unix.WaitStatus
			for {
				// inside loop wait for any child and print its reapedPid
				// hand that varible to Wait4 as pointer
				reapedPid, reapError := unix.Wait4(-1, &waitValue, 0, nil)
				if reapError != nil {
					fmt.Fprintln(os.Stderr, "Reaping error:", reapError)
					os.Exit(1)
				}
				// if reapedPid == commandPid stop the loop
				if commandPid == reapedPid {
					break
				}
			}
			// use the WaitStatus variable exit with exit code instad of temp one
			os.Exit(waitValue.ExitStatus())
		}

		// search $PATH for cfg.command[0]
		fullPath, pathErr := exec.LookPath(cfg.Command[0])
		// if error print error message and exit 127
		if pathErr != nil {
			fmt.Fprintln(os.Stderr, "Full path was not resolved due to", pathErr)
			os.Exit(127)
		}
		// full path found then exec will use full path
		childSwapErr := unix.Exec(fullPath, cfg.Command, os.Environ())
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
