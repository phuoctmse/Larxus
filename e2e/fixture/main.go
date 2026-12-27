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
	"strings"
	"syscall"
	"time"
)

const (
	ownerOnly     = 0o600
	readableByAll = 0o644
	writableByAll = 0o777
	hungryMemory  = 128 << 20
	pollInterval  = 10 * time.Millisecond
)

func main() {
	if err := run(context.Background(), filepath.Base(os.Args[0]), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, name string, args []string) error {
	folder := os.Getenv("DATA")
	stored := filepath.Join(folder, cmp.Or(os.Getenv("FILE"), "value"))

	if name == "sh" {
		return runAsShell(ctx, args[1])
	}

	if os.Getenv("WARMUP") != "" && slices.Contains([]string{"put", "get", "ok"}, args[0]) {
		if err := checkListening(ctx); err != nil {
			return err
		}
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

	if os.Getenv("WARN") != "" {
		fmt.Fprintln(os.Stderr, "this value is old")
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

func runAsShell(ctx context.Context, line string) error {
	words := strings.Fields(line)
	command := exec.CommandContext(ctx, words[0], words[1:]...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr

	return command.Run()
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

	return os.WriteFile(file, nil, ownerOnly)
}

func failOnceStored(file string) error {
	for {
		if _, err := os.Stat(file); err == nil {
			return errors.New("cannot keep the value")
		}

		time.Sleep(pollInterval)
	}
}

func prepare(folder string) error {
	if os.Getenv("OPEN") != "" {
		if err := os.Chmod(folder, writableByAll); err != nil {
			return err
		}
	}

	if err := store(filepath.Join(folder, "started"), nil); err != nil && !isShared() {
		return err
	}

	return setUpSlowly()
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

func serve(ctx context.Context, folder string) error {
	if os.Getenv("CRASH") != "" {
		return errors.New("cannot log in with " + os.Getenv("DB_PASSWORD"))
	}

	if os.Getenv("HUNGRY") != "" {
		runtime.KeepAlive(bytes.Repeat([]byte{1}, hungryMemory))
	}

	if stopped, err := warmUp(); stopped || err != nil {
		return err
	}

	if err := wipe(folder); err != nil {
		return err
	}

	if err := writeOutsideData(); err != nil {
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
