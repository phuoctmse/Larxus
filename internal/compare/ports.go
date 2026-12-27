package compare

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	tcpSuffix          = "/tcp"
	udpSuffix          = "/udp"
	tcpListen          = "0A"
	udpUnconnected     = "07"
	socketStateField   = 3
	ipv4HexLen         = 8
	ipv6Loopback       = "00000000000000000000000001000000"
	ipv4InIPv6Prefix   = "0000000000000000FFFF0000"
	loopbackSuffix     = "7F"
	firstEphemeralPort = 32768
	maxStartsAgain     = 2
)

func (r *runner) readPorts(ctx context.Context, id string, side subject, facts *Facts) error {
	name := "larxus-" + r.runID + "-" + side.side + "-ports"
	defer r.removeContainer(ctx, name)

	sockets, err := r.docker.Sockets(ctx, engine.SocketQuery{
		Name: name, Image: side.image, Architecture: side.architecture, Container: id,
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if err != nil {
		facts.PortsError = "larxus could not read the open ports: " + said(Probe{Output: err.Error()})

		return nil
	}

	facts.Ports = listeningPorts(sockets)

	return nil
}

func (r *runner) confirmUDPPorts(ctx context.Context, oldSubject, newSubject subject, seen *observations) error {
	oldFacts, newFacts := &seen.oldImage, &seen.newImage
	if !newFacts.Started || oldFacts.PortsError != "" || newFacts.PortsError != "" {
		return nil
	}

	if mayStillOpenPorts(*oldFacts, r.options) {
		return nil
	}

	onlyOld := udpPorts(minus(oldFacts.Ports, newFacts.Ports))
	onlyNew := udpPorts(minus(newFacts.Ports, oldFacts.Ports))

	var (
		oldErr, newErr error
		both           sync.WaitGroup
	)

	both.Go(func() { oldErr = r.confirmPorts(ctx, oldSubject, onlyOld, oldFacts) })
	both.Go(func() { newErr = r.confirmPorts(ctx, newSubject, onlyNew, newFacts) })
	both.Wait()

	return errors.Join(oldErr, newErr)
}

func udpPorts(ports []string) []string {
	return slices.DeleteFunc(ports, func(port string) bool { return !strings.HasSuffix(port, udpSuffix) })
}

func (r *runner) confirmPorts(ctx context.Context, side subject, suspects []string, facts *Facts) error {
	first := facts.Ports

	for range maxStartsAgain {
		if len(suspects) == 0 {
			return nil
		}

		listed := strings.Join(shorten(suspects), ", ")
		r.logf("%s: starting %s again, because only this image had %s open", side.side, side.image, listed)

		again, err := r.startAgain(ctx, side)
		if err != nil {
			return err
		}

		if failure := again.portsFailure(); failure != "" {
			facts.Ports = minus(facts.Ports, suspects)
			facts.PortsUnsure = fmt.Sprintf(
				"only the %s image had %s open, and larxus could not check that it always does, because %s",
				side.side, listed, failure)

			return nil
		}

		passing := minus(suspects, again.Ports)
		facts.PassingPorts = append(facts.PassingPorts, passing...)
		facts.Ports = minus(facts.Ports, passing)
		suspects = minus(suspects, passing)

		if slices.Equal(first, again.Ports) {
			return nil
		}
	}

	return nil
}

func (f Facts) portsFailure() string {
	if !f.Started {
		return "another start failed: " + f.StartError
	}

	return f.PortsError
}

func (r *runner) startAgain(ctx context.Context, side subject) (Facts, error) {
	var facts Facts

	side.side += "-again"
	side.volumes = map[string]string{}
	name := "larxus-" + r.runID + "-" + side.side

	defer r.removeVolumes(ctx, side.volumes)
	defer r.removeContainer(ctx, name)

	if err := r.createVolumes(ctx, side); err != nil {
		return facts, err
	}

	id, err := r.create(ctx, name, side.image, side.volumes)
	if err != nil {
		return facts, err
	}

	_, err = r.lookAtRunning(ctx, id, side, &facts)

	return facts, err
}

func listeningPorts(tables engine.SocketTables) []string {
	ports := map[string]bool{}

	for _, table := range []struct{ sockets, state, protocol string }{
		{tables.TCP, tcpListen, tcpSuffix},
		{tables.UDP, udpUnconnected, udpSuffix},
	} {
		for line := range strings.Lines(table.sockets) {
			if port, ok := reachablePort(line, table.state); ok {
				ports[port+table.protocol] = true
			}
		}
	}

	return slices.Sorted(maps.Keys(ports))
}

func reachablePort(socketLine, state string) (string, bool) {
	fields := strings.Fields(socketLine)
	if len(fields) <= socketStateField || fields[socketStateField] != state {
		return "", false
	}

	address, hexPort, ok := strings.Cut(fields[1], ":")
	if !ok || isLoopback(address) {
		return "", false
	}

	port, err := strconv.ParseUint(hexPort, 16, 16)
	if err != nil || port >= firstEphemeralPort {
		return "", false
	}

	return strconv.FormatUint(port, 10), true
}

func isLoopback(address string) bool {
	isIPv4 := len(address) == ipv4HexLen || strings.HasPrefix(address, ipv4InIPv6Prefix)

	return address == ipv6Loopback || (isIPv4 && strings.HasSuffix(address, loopbackSuffix))
}
