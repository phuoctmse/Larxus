package engine

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

//go:embed sockets/amd64 sockets/arm64
var socketReaders embed.FS

const (
	socketReaderName  = "larxus-sockets"
	socketReaderMode  = 0o755
	socketTableTitle  = "local_address"
	socketUDPMark     = "udp\n"
	socketOutputLimit = 4 << 20
	nobody            = "65534:65534"
	wholeLog          = "all"
)

type SocketQuery struct {
	Name, Image, Architecture, Container string
}

type SocketTables struct {
	TCP, UDP string
}

func (c *Client) Sockets(ctx context.Context, query SocketQuery) (SocketTables, error) {
	program, err := socketReaders.ReadFile("sockets/" + query.Architecture)
	if err != nil || strings.Contains(query.Architecture, ".") {
		return SocketTables{}, fmt.Errorf("larxus has no program for %s images", cmp.Or(query.Architecture, "unknown"))
	}

	id, err := c.createSocketReader(ctx, query)
	if err != nil {
		return SocketTables{}, err
	}

	if err = c.copyProgram(ctx, id, program); err != nil {
		return SocketTables{}, err
	}

	if err = c.Start(ctx, id); err != nil {
		return SocketTables{}, err
	}

	if err = c.waitForSuccess(ctx, id); err != nil {
		return SocketTables{}, err
	}

	output, err := c.printed(ctx, id, wholeLog, socketOutputLimit)
	tcp, udp, _ := strings.Cut(output, socketUDPMark)

	switch {
	case err != nil:
		return SocketTables{}, err
	case len(output) >= socketOutputLimit:
		return SocketTables{}, errors.New("the container has too many sockets")
	case !strings.Contains(tcp, socketTableTitle):
		return SocketTables{}, errors.New("the program that reads them printed no TCP table")
	case !strings.Contains(udp, socketTableTitle):
		return SocketTables{}, errors.New("the program that reads them printed no UDP table")
	default:
		return SocketTables{TCP: tcp, UDP: udp}, nil
	}
}

func (c *Client) createSocketReader(ctx context.Context, query SocketQuery) (string, error) {
	var reader created

	body := map[string]any{
		"Image": query.Image, "Entrypoint": []string{"/" + socketReaderName}, "User": nobody, "WorkingDir": "/",
		labelsField:   c.labels(),
		"Healthcheck": Healthcheck{Test: []string{"NONE"}},
		"HostConfig": map[string]any{
			"NetworkMode": "container:" + query.Container,
			"CapDrop":     []string{"ALL"}, "SecurityOpt": []string{"no-new-privileges"},
			"LogConfig": map[string]string{"Type": "json-file"},
		},
	}

	err := c.call(context.WithoutCancel(ctx), http.MethodPost, "/containers/create",
		url.Values{"name": {query.Name}}, body, &reader)
	if err != nil {
		return "", err
	}

	return reader.ID, ctx.Err()
}

func (c *Client) copyProgram(ctx context.Context, id string, program []byte) error {
	var packed bytes.Buffer

	archive := tar.NewWriter(&packed)
	header := &tar.Header{Name: socketReaderName, Mode: socketReaderMode, Size: int64(len(program))}

	if err := archive.WriteHeader(header); err != nil {
		return err
	}

	if _, err := archive.Write(program); err != nil {
		return err
	}

	if err := archive.Close(); err != nil {
		return err
	}

	res, err := c.send(ctx, http.MethodPut, "/containers/"+id+"/archive", url.Values{"path": {"/"}},
		content{"application/x-tar", &packed})
	if err != nil {
		return err
	}
	defer res.Body.Close()

	_, err = io.Copy(io.Discard, res.Body)

	return err
}

type exit struct {
	Code int `json:"StatusCode"`
}

func (c *Client) waitForSuccess(ctx context.Context, id string) error {
	var end exit

	if err := c.call(ctx, http.MethodPost, "/containers/"+id+"/wait", nil, nil, &end); err != nil {
		return err
	}

	if end.Code != 0 {
		return fmt.Errorf("the program that reads them stopped with exit code %d", end.Code)
	}

	return nil
}
