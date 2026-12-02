package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strconv"
)

const usage = `Usage: procshed <command> [options]

Commands:
  create    Copy the rootfs of containers from config
  start     Start created containers from config
  stop      Stop running containers from config
  delete    Remove the rootfs of stopped containers from config
  list      List created containers
  exec      Execute a command in a running container

Options:
  -config string  Path to config file (default "containers.yaml")
`

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}

	switch os.Args[1] {
	case "create":
		cmdCreate(os.Args[2:])
	case "start":
		cmdStart(os.Args[2:])
	case "stop":
		cmdStop(os.Args[2:])
	case "delete":
		cmdDelete(os.Args[2:])
	case "list":
		cmdList(os.Args[2:])
	case "exec":
		cmdExec(os.Args[2:])
	case "init":
		// Re-exec entry point for child process inside namespace.
		// This is called internally and not exposed to the user.
		cmdInit()
	case "version":
		printVersion()
	default:
		slog.Error("unknown command", "command", os.Args[1])
		fmt.Fprint(os.Stderr, usage)
		os.Exit(1)
	}
}

func loadConfigFromArgs(command string, args []string) *Config {
	fs := flag.NewFlagSet(command, flag.ExitOnError)
	configPath := fs.String("config", "containers.yaml", "path to config file")
	fs.Parse(args)

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}
	return cfg
}

func cmdCreate(args []string) {
	cfg := loadConfigFromArgs("create", args)

	for name, ct := range cfg.Containers {
		if err := RootfsCreate(name, ct.Rootfs); err != nil {
			slog.Error("failed to create container", "name", name, "error", err)
			os.Exit(1)
		}
	}
}

func cmdStart(args []string) {
	cfg := loadConfigFromArgs("start", args)

	// Not checked in the start loop: a missing rootfs would leave the config partly started
	for name := range cfg.Containers {
		if !rootfsExists(name) {
			slog.Error("container is not created", "name", name)
			os.Exit(1)
		}
	}

	for name, ct := range cfg.Containers {
		if err := ContainerStart(name, &ct); err != nil {
			slog.Error("failed to start container", "name", name, "error", err)
			os.Exit(1)
		}
	}
}

func cmdStop(args []string) {
	cfg := loadConfigFromArgs("stop", args)

	failed := false
	for name := range cfg.Containers {
		if err := ContainerStop(name); err != nil {
			slog.Error("failed to stop container", "name", name, "error", err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

func cmdDelete(args []string) {
	cfg := loadConfigFromArgs("delete", args)

	// Not checked in the delete loop: a running container would leave the config partly deleted
	for name := range cfg.Containers {
		if isRunning(name) {
			slog.Error("container is running", "name", name)
			os.Exit(1)
		}
	}

	for name := range cfg.Containers {
		slog.Info("deleting container", "name", name)
		if err := ContainerDelete(name); err != nil {
			slog.Error("failed to delete container", "name", name, "error", err)
			os.Exit(1)
		}
	}
}

func cmdList(args []string) {
	containers, err := ContainerList()
	if err != nil {
		slog.Error("failed to list containers", "error", err)
		os.Exit(1)
	}

	if len(containers) == 0 {
		fmt.Println("No containers")
		return
	}

	fmt.Printf("%-20s %-10s %s\n", "NAME", "STATE", "PID")
	for _, c := range containers {
		pid := "-"
		if c.State == stateRunning {
			pid = strconv.Itoa(c.PID)
		}
		fmt.Printf("%-20s %-10s %s\n", c.Name, c.State, pid)
	}
}

func cmdExec(args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: procshed exec <container-name> <command> [args...]")
		os.Exit(1)
	}

	name := args[0]
	command := args[1:]

	code, err := ContainerExec(name, command)
	if err != nil {
		slog.Error("failed to exec", "name", name, "error", err)
		os.Exit(1)
	}
	os.Exit(code)
}
