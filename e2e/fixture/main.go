package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	exitNotFound    = 127
	ownerOnly       = 0o600
	ownFolder       = 0o700
	readableByAll   = 0o644
	changeableByAll = 0o666
	writableByAll   = 0o777
	hungryMemory    = 128 << 20
	largeFile       = 3 << 20
	pollInterval    = 10 * time.Millisecond

	bulkFile        = 192 << 20
	bulkShrunk      = 1 << 20
	shrunkTime      = time.Millisecond
	grownTime       = 15 * time.Millisecond
	lateWriteDelay  = time.Second
	passesUntilDone = 2

	firstChangingPort = 6000
	changingPorts     = 26000
)

func main() {
	if err := run(context.Background(), filepath.Base(os.Args[0]), os.Args[1:]); err != nil {
		os.Exit(report(err))
	}
}

type notFoundError struct{ command string }

func (e notFoundError) Error() string { return "sh: 1: " + e.command + ": not found" }

func report(err error) int {
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode()
	}

	if _, ok := errors.AsType[notFoundError](err); ok {
		return exitNotFound
	}

	fmt.Fprintln(os.Stderr, err)

	return 1
}

func run(ctx context.Context, name string, args []string) error {
	folder, err := dataFolder()
	if err != nil {
		return err
	}

	stored := filepath.Join(folder, cmp.Or(os.Getenv("FILE"), "value"))

	if line := shellLine(name, args); line != "" {
		return runAsShell(ctx, line)
	}

	if os.Getenv("WARMUP") != "" && slices.Contains([]string{"put", "get", "ok"}, args[0]) {
		if err := checkListening(ctx); err != nil {
			return err
		}
	}

	if args[0] == os.Getenv("REFUSE") {
		return errors.New("NOREPLICAS refused to " + args[0])
	}

	switch args[0] {
	case "put":
		return store(stored, []byte(args[1]))
	case "get":
		return show(stored)
	case "ok":
		return nil
	case "offline":
		return checkOffline()
	case "listening":
		return checkListening(ctx)
	case "serve":
		return serve(ctx, folder)
	default:
		return fmt.Errorf("unknown command %s", args[0])
	}
}

func shellLine(name string, args []string) string {
	helper := os.Getenv("HELPER")

	switch {
	case name == "sh":
		return args[1]
	case name == "client" && helper != "":
		return "sh -c " + helper
	default:
		return ""
	}
}

func dataFolder() (string, error) {
	folder := os.Getenv("DATA")
	if os.Getenv("BY_HOSTNAME") == "" {
		return folder, nil
	}

	hostname, err := os.Hostname()

	return filepath.Join(folder, hostname), err
}

func isShared() bool { return os.Getenv("SHARED") != "" }

func store(file string, content []byte) error {
	if isShared() {
		return os.WriteFile(file, content, readableByAll)
	}

	return os.WriteFile(file, content, ownerOnly)
}

func show(file string) error {
	value, err := os.ReadFile(file)
	if err != nil {
		return err
	}

	if err := warn(file); err != nil {
		return err
	}

	lines := strings.Split(string(value), "\n")
	if os.Getenv("REVERSE") != "" {
		slices.Reverse(lines)
	}

	if os.Getenv("DROP") != "" {
		lines = lines[:len(lines)-1]
	}

	fmt.Fprintln(os.Stdout, strings.Join(lines, "\n"))

	return nil
}

func warn(file string) error {
	if warnings := os.Getenv("WARN"); warnings != "" {
		fmt.Fprintln(os.Stderr, strings.ReplaceAll(warnings, ";", "\n"))
	}

	if os.Getenv("RECOVER") == "" {
		return nil
	}

	stored, err := os.Stat(file)
	if err != nil {
		return err
	}

	started, err := os.Stat(filepath.Join(filepath.Dir(file), "started"))
	if err != nil {
		return err
	}

	if started.ModTime().After(stored.ModTime()) {
		fmt.Fprintln(os.Stderr, "recovered")
	}

	return nil
}

func runAsShell(ctx context.Context, script string) error {
	var err error

	for always := range strings.SplitSeq(script, "; ") {
		for line := range strings.SplitSeq(always, " && ") {
			if err = runLine(ctx, line); err != nil {
				break
			}
		}
	}

	return err
}

func runLine(ctx context.Context, line string) error {
	words := strings.Fields(line)
	command := exec.CommandContext(ctx, words[0], words[1:]...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr

	err := command.Run()
	if errors.Is(err, exec.ErrNotFound) {
		missing := notFoundError{words[0]}
		fmt.Fprintln(os.Stderr, missing)

		return missing
	}

	return err
}

func checkOffline() error {
	interfaces, err := net.Interfaces()
	if err != nil {
		return err
	}

	for _, found := range interfaces {
		if found.Flags&net.FlagLoopback == 0 && found.Flags&net.FlagUp != 0 {
			return fmt.Errorf("network interface %s is up", found.Name)
		}
	}

	return nil
}

func checkListening(ctx context.Context) error {
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", os.Getenv("LISTEN"))
	if err != nil {
		return err
	}

	return connection.Close()
}

func writeOutsideData() error {
	file := os.Getenv("ALSO_WRITE")
	if file == "" {
		return nil
	}

	return storeBelowNewFolder(file, nil)
}

func writeLargeFile() error {
	file := os.Getenv("LARGE")
	if file == "" {
		return nil
	}

	return storeBelowNewFolder(file, make([]byte, largeFile))
}

func storeBelowNewFolder(file string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), ownFolder); err != nil {
		return err
	}

	return os.WriteFile(file, content, ownerOnly)
}

func failOnceStored(file string) error {
	for {
		if _, err := os.Stat(file); err == nil {
			return errors.New("cannot keep the value")
		}

		time.Sleep(pollInterval)
	}
}

func prepareOnce(folder string) error {
	value := filepath.Join(folder, "value")
	if _, err := os.Stat(value); err == nil {
		return nil
	}

	nextSecond := time.Now().Truncate(time.Second).Add(time.Second)
	time.Sleep(time.Until(nextSecond.Add(pollInterval)))

	if err := os.WriteFile(filepath.Join(folder, "conf"), nil, readableByAll); err != nil {
		return err
	}

	if err := os.WriteFile(value, nil, ownerOnly); err != nil {
		return err
	}

	return os.Chmod(value, changeableByAll)
}

func prepare(folder string) error {
	if err := os.MkdirAll(folder, ownFolder); err != nil {
		return err
	}

	if os.Getenv("ONCE") != "" {
		return prepareOnce(folder)
	}

	if os.Getenv("BULK") != "" {
		return prepareBulk(folder)
	}

	if os.Getenv("OPEN") != "" {
		if err := os.Chmod(folder, writableByAll); err != nil {
			return err
		}
	}

	if place := os.Getenv("CHMOD"); place != "" {
		if err := os.Chmod(place, writableByAll); err != nil {
			return err
		}
	}

	if err := markStarted(folder); err != nil {
		return err
	}

	return setUpInSteps(filepath.Join(folder, "setup"))
}

func setUpInSteps(marker string) error {
	if os.Getenv("HALFWAY") == "" {
		return setUpSlowly()
	}

	done, err := os.ReadFile(marker)
	if err == nil && len(done) == 0 {
		return errors.New("the data was left half set up")
	}

	if err := store(marker, nil); err != nil {
		return err
	}

	if err := setUpSlowly(); err != nil {
		return err
	}

	return store(marker, []byte("done"))
}

func markStarted(folder string) error {
	if os.Getenv("QUIET") != "" {
		return nil
	}

	if err := store(filepath.Join(folder, "started"), nil); err != nil && !isShared() {
		return err
	}

	return nil
}

func prepareBulk(folder string) error {
	for name, size := range map[string]int64{"big": bulkFile, "churn": bulkFile, "zz": 0} {
		file := filepath.Join(folder, name)
		if _, err := os.Stat(file); err == nil {
			continue
		}

		if err := os.WriteFile(file, nil, readableByAll); err != nil {
			return err
		}

		if err := os.Truncate(file, size); err != nil {
			return err
		}
	}

	if os.Getenv("CHURN") != "" {
		go churn(filepath.Join(folder, "churn"))
	}

	return nil
}

func churn(file string) {
	for {
		if os.Truncate(file, bulkShrunk) != nil {
			return
		}

		time.Sleep(shrunkTime)

		if os.Truncate(file, bulkFile) != nil {
			return
		}

		time.Sleep(grownTime)
	}
}

func writeAfterReady(listener net.Listener, file string) {
	for range passesUntilDone {
		connection, err := listener.Accept()
		if err != nil || connection.Close() != nil {
			return
		}
	}

	time.Sleep(lateWriteDelay)

	if err := os.WriteFile(file, []byte("late"), readableByAll); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func setUpSlowly() error {
	delay := os.Getenv("SLOW")
	if delay == "" {
		return nil
	}

	signal.Ignore(syscall.SIGTERM)

	duration, err := time.ParseDuration(delay)
	time.Sleep(duration)

	return err
}

func beforePreparing(folder string) (bool, error) {
	if stopped, err := warmUp(); stopped || err != nil {
		return stopped, err
	}

	if err := refuseSecondStart(folder); err != nil {
		return false, err
	}

	if err := wipe(folder); err != nil {
		return false, err
	}

	return false, errors.Join(writeOutsideData(), writeLargeFile())
}

func refuseSecondStart(folder string) error {
	if os.Getenv("SINGLEUSE") == "" {
		return nil
	}

	if err := os.MkdirAll(folder, ownFolder); err != nil {
		return err
	}

	return os.Mkdir(filepath.Join(folder, "used"), ownFolder)
}

func wipe(folder string) error {
	if os.Getenv("WIPE") == "" {
		return nil
	}

	err := os.Remove(filepath.Join(folder, "value"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return err
}

func warmUp() (bool, error) {
	delay := os.Getenv("WARMUP")
	if delay == "" {
		return false, nil
	}

	duration, err := time.ParseDuration(delay)
	if err != nil {
		return false, err
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)

	defer signal.Stop(stop)

	select {
	case <-stop:
		return true, nil
	case <-time.After(duration):
		return false, nil
	}
}

func receive(connection net.PacketConn) {
	for {
		if _, _, err := connection.ReadFrom(nil); err != nil {
			return
		}
	}
}

func listenUDP(ctx context.Context) error {
	changingNano := time.Now().UnixNano()

	for place := range strings.FieldsSeq(os.Getenv("LISTEN_UDP")) {
		network, address, _ := strings.Cut(place, "/")
		changingNano++
		port := firstChangingPort + changingNano%changingPorts
		address = strings.Replace(address, "changing", strconv.FormatInt(port, 10), 1)

		connection, err := (&net.ListenConfig{}).ListenPacket(ctx, network, address)
		if err != nil {
			return err
		}

		go receive(connection)
	}

	return nil
}

func serve(ctx context.Context, folder string) error {
	if os.Getenv("CRASH") != "" {
		return errors.New("cannot log in with " + os.Getenv("DB_PASSWORD"))
	}

	if os.Getenv("HUNGRY") != "" {
		runtime.KeepAlive(bytes.Repeat([]byte{1}, hungryMemory))
	}

	if stopped, err := beforePreparing(folder); stopped || err != nil {
		return err
	}

	if err := prepare(folder); err != nil {
		return err
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM)

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", os.Getenv("LISTEN"))
	if err != nil {
		return err
	}

	if err := listenUDP(ctx); err != nil {
		return err
	}

	if os.Getenv("LATE") != "" {
		go writeAfterReady(listener, filepath.Join(folder, "zz"))
	}

	if os.Getenv("FRAGILE") != "" {
		return failOnceStored(filepath.Join(folder, "value"))
	}

	for range stop {
		if os.Getenv("STUBBORN") == "" {
			break
		}
	}

	if isShared() {
		if err := store(filepath.Join(folder, "stopped"), nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}

	return listener.Close()
}
