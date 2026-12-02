package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Not under the rootfs directory: on tmpfs, a reboot leaves every container stopped
const stateDir = "/run/procshed"

const (
	stopTimeout      = 10 * time.Second
	stopPollInterval = 50 * time.Millisecond
)

const (
	stateRunning = "running"
	stateStopped = "stopped"
)

// ContainerState records the init process of a running container.
type ContainerState struct {
	Name      string `json:"name"`
	PID       int    `json:"pid"`
	StartTime uint64 `json:"start_time"`
}

func stateFilePath(name string) string {
	return filepath.Join(stateDir, name, "state.json")
}

func saveState(state *ContainerState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("marshaling state: %w", err)
	}
	path := stateFilePath(state.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

func loadState(name string) (*ContainerState, error) {
	data, err := os.ReadFile(stateFilePath(name))
	if err != nil {
		return nil, err
	}
	var state ContainerState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("unmarshaling state: %w", err)
	}
	return &state, nil
}

func removeState(name string) error {
	return os.RemoveAll(filepath.Dir(stateFilePath(name)))
}

// runningState returns the state of the container if its process is alive.
func runningState(name string) (*ContainerState, bool) {
	state, err := loadState(name)
	if err != nil {
		return nil, false
	}
	return state, isContainerProcess(state)
}

func isRunning(name string) bool {
	_, running := runningState(name)
	return running
}

// ContainerStart starts a created container.
func ContainerStart(name string, cfg *ContainerConfig) error {
	if isRunning(name) {
		slog.Info("container already running", "name", name)
		return nil
	}
	if !rootfsExists(name) {
		return fmt.Errorf("container %s is not created", name)
	}

	cleanupNetworks(name)
	if err := removeState(name); err != nil {
		return fmt.Errorf("removing stale state: %w", err)
	}

	hostname := cfg.Hostname
	if hostname == "" {
		hostname = name
	}

	cmd, err := startInitProcess(rootfsDir(name), hostname)
	if err != nil {
		return err
	}

	pid := cmd.Process.Pid

	if err := setupContainerNetworks(name, cfg.Networks, pid); err != nil {
		killInit(cmd)
		return err
	}

	startTime, err := getProcessStartTime(pid)
	if err != nil {
		killInit(cmd)
		return fmt.Errorf("getting process start time: %w", err)
	}

	state := &ContainerState{
		Name:      name,
		PID:       pid,
		StartTime: startTime,
	}
	if err := saveState(state); err != nil {
		killInit(cmd)
		return fmt.Errorf("saving state: %w", err)
	}

	slog.Info("container started", "name", name, "pid", pid)

	go func() {
		cmd.Wait()
	}()

	return nil
}

// ContainerStop stops a container and keeps its rootfs.
func ContainerStop(name string) error {
	if state, running := runningState(name); running {
		slog.Info("killing container process", "name", name, "pid", state.PID)
		syscall.Kill(state.PID, syscall.SIGKILL)
		if err := waitForExit(state); err != nil {
			return err
		}
	}

	cleanupNetworks(name)

	return removeState(name)
}

// waitForExit waits until the init process recorded in state has exited.
// On timeout the state is left in place, so the container still shows as running.
func waitForExit(state *ContainerState) error {
	deadline := time.Now().Add(stopTimeout)
	for !processExited(state) {
		if time.Now().After(deadline) {
			return fmt.Errorf("container %s did not exit within %s (pid %d)", state.Name, stopTimeout, state.PID)
		}
		time.Sleep(stopPollInterval)
	}
	return nil
}

// processExited reports whether the init process recorded in state has
// exited, counting a zombie as exited.
func processExited(state *ContainerState) bool {
	if !isContainerProcess(state) {
		return true
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", state.PID))
	if err != nil {
		return true
	}
	// Not waiting for the zombie to be reaped: that is up to whichever process
	// adopted it, and the kernel has ended every process in the PID namespace
	// before its init becomes a zombie
	processState, err := parseProcessState(string(data))
	return err == nil && processState == "Z"
}

// ContainerDelete removes the rootfs of a stopped container.
func ContainerDelete(name string) error {
	if isRunning(name) {
		return fmt.Errorf("container %s is running", name)
	}
	if err := removeState(name); err != nil {
		return err
	}
	return RootfsDelete(name)
}

// isContainerProcess checks whether the process recorded in the state is
// still the same process that procshed started. It verifies both that the
// PID exists and that its kernel start time matches the recorded value.
// This prevents false positives from PID reuse after a reboot.
func isContainerProcess(state *ContainerState) bool {
	if err := syscall.Kill(state.PID, 0); err != nil {
		return false
	}

	currentStartTime, err := getProcessStartTime(state.PID)
	if err != nil {
		return false
	}

	return currentStartTime == state.StartTime
}

// getProcessStartTime reads the process start time (field 22) from
// /proc/<pid>/stat. This value is measured in clock ticks since boot
// and is unique per PID lifecycle, making it reliable for detecting
// PID reuse across reboots.
func getProcessStartTime(pid int) (uint64, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, err
	}

	return parseStartTime(string(data))
}

// parseStartTime extracts the start time (field 22) from the content
// of /proc/<pid>/stat. The comm field (field 2) is enclosed in
// parentheses and may contain spaces, parentheses, and other
// characters, so parsing starts from the last ')'.
func parseStartTime(content string) (uint64, error) {
	closeParen := strings.LastIndex(content, ")")
	if closeParen < 0 {
		return 0, fmt.Errorf("unexpected format in proc stat: no closing parenthesis")
	}

	// Fields after ") " start at field 3
	fields := strings.Fields(content[closeParen+2:])
	if len(fields) < 20 {
		return 0, fmt.Errorf("not enough fields in proc stat: got %d, need 20", len(fields))
	}

	// starttime is field 22 overall, which is index 19 in the fields after ")"
	// (fields after ")" start at field 3, so field 22 = index 22-3 = 19)
	startTime, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parsing starttime: %w", err)
	}

	return startTime, nil
}

// parseProcessState extracts the state (field 3) from the content of
// /proc/<pid>/stat, such as "R", "S", "D" or "Z".
func parseProcessState(content string) (string, error) {
	closeParen := strings.LastIndex(content, ")")
	if closeParen < 0 {
		return "", fmt.Errorf("unexpected format in proc stat: no closing parenthesis")
	}

	fields := strings.Fields(content[closeParen+1:])
	if len(fields) == 0 {
		return "", fmt.Errorf("no state in proc stat")
	}

	return fields[0], nil
}

// startInitProcess re-execs the procshed binary with the "init" command
// inside new namespaces.
func startInitProcess(rootfs, hostname string) (*exec.Cmd, error) {
	initCfg := InitConfig{
		Rootfs:   rootfs,
		Hostname: hostname,
	}
	initData, err := json.Marshal(initCfg)
	if err != nil {
		return nil, fmt.Errorf("marshaling init config: %w", err)
	}

	cmd := exec.Command("/proc/self/exe", "init")
	cmd.Env = append(os.Environ(), "PROCSHED_INIT="+string(initData))
	cmd.Stdin = nil
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWNS |
			syscall.CLONE_NEWPID |
			syscall.CLONE_NEWUTS |
			syscall.CLONE_NEWIPC |
			syscall.CLONE_NEWNET,
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting container process: %w", err)
	}

	return cmd, nil
}

// setupContainerNetworks creates veth pairs and connects the container to bridges.
func setupContainerNetworks(name string, networks []NetworkConfig, pid int) error {
	for i, net := range networks {
		vethHost := VethName(name, i)
		vethContainer := fmt.Sprintf("eth%d", i)
		if err := NetworkSetup(vethHost, vethContainer, net.Bridge, net.Address, pid); err != nil {
			return fmt.Errorf("network setup [%d]: %w", i, err)
		}
	}
	return nil
}

// cleanupNetworks removes the host-side veths of the container.
func cleanupNetworks(name string) {
	for i := 0; i < 100; i++ {
		if !NetworkCleanup(VethName(name, i)) {
			break
		}
	}
}

// killInit terminates an init process that failed to be set up.
func killInit(cmd *exec.Cmd) {
	cmd.Process.Kill()
	cmd.Wait()
}

// ContainerStatus is the state of a created container.
type ContainerStatus struct {
	Name  string
	State string
	PID   int
}

// ContainerList returns all created containers.
func ContainerList() ([]ContainerStatus, error) {
	entries, err := os.ReadDir(containersDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var result []ContainerStatus
	for _, entry := range entries {
		if !entry.IsDir() || !rootfsExists(entry.Name()) {
			continue
		}
		result = append(result, containerStatus(entry.Name()))
	}

	return result, nil
}

func containerStatus(name string) ContainerStatus {
	state, running := runningState(name)
	if !running {
		return ContainerStatus{Name: name, State: stateStopped}
	}
	return ContainerStatus{Name: name, State: stateRunning, PID: state.PID}
}

// ContainerExec runs a command inside an existing container's namespaces
// and returns its exit code.
func ContainerExec(name string, command []string) (int, error) {
	state, running := runningState(name)
	if !running {
		return 0, fmt.Errorf("container %s is not running", name)
	}

	// Enter the container's namespaces via nsenter
	args := []string{
		"-t", strconv.Itoa(state.PID),
		"-m", "-p", "-u", "-i", "-n",
		"--",
	}
	args = append(args, command...)

	cmd := exec.Command("nsenter", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return commandExitCode(cmd.Run())
}

// commandExitCode returns the exit code of a command that ran, following the
// shell convention of 128+signal for a command killed by a signal. An error
// other than an exit status is returned as it is.
func commandExitCode(err error) (int, error) {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return 0, err
	}
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal()), nil
	}
	return exitErr.ExitCode(), nil
}
