package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Docker is a minimal Docker Engine API client over the local unix socket.
type Docker struct {
	c    *http.Client
	base string
}

type DockerError struct {
	Status  int
	Message string
}

func (e *DockerError) Error() string { return fmt.Sprintf("docker %d: %s", e.Status, e.Message) }

func IsDockerStatus(err error, status int) bool {
	de, ok := err.(*DockerError)
	return ok && de.Status == status
}

func NewDocker(sock string) *Docker {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Docker{c: &http.Client{Transport: tr}, base: "http://docker/v1.45"}
}

func (d *Docker) raw(ctx context.Context, method, path string, q url.Values, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	u := d.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return d.c.Do(req)
}

func (d *Docker) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	resp, err := d.raw(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		var m struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &m) != nil || m.Message == "" {
			m.Message = string(b)
		}
		return &DockerError{Status: resp.StatusCode, Message: m.Message}
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

func (d *Docker) CreateContainer(ctx context.Context, name string, cfg map[string]any) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := d.do(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, cfg, &out)
	return out.ID, err
}

func (d *Docker) Start(ctx context.Context, id string) error {
	return d.do(ctx, http.MethodPost, "/containers/"+id+"/start", nil, nil, nil)
}

func (d *Docker) Stop(ctx context.Context, id string, timeoutSec int) error {
	err := d.do(ctx, http.MethodPost, "/containers/"+id+"/stop", url.Values{"t": {fmt.Sprint(timeoutSec)}}, nil, nil)
	if IsDockerStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

func (d *Docker) Remove(ctx context.Context, id string) error {
	err := d.do(ctx, http.MethodDelete, "/containers/"+id, url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
	if IsDockerStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

type ContainerInfo struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"`
	State struct {
		Status  string `json:"Status"`
		Running bool   `json:"Running"`
		Paused  bool   `json:"Paused"`
		Pid     int    `json:"Pid"`
	} `json:"State"`
	Config struct {
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (d *Docker) Inspect(ctx context.Context, id string) (*ContainerInfo, error) {
	var ci ContainerInfo
	if err := d.do(ctx, http.MethodGet, "/containers/"+id+"/json", nil, nil, &ci); err != nil {
		return nil, err
	}
	return &ci, nil
}

type ContainerSummary struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	State  string            `json:"State"`
	Labels map[string]string `json:"Labels"`
}

func (d *Docker) ListContainers(ctx context.Context, label string) ([]ContainerSummary, error) {
	f, _ := json.Marshal(map[string][]string{"label": {label}})
	var out []ContainerSummary
	err := d.do(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}, "filters": {string(f)}}, nil, &out)
	return out, err
}

func (d *Docker) Commit(ctx context.Context, container, repo, tag string, labels map[string]string) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	q := url.Values{"container": {container}, "repo": {repo}, "tag": {tag}, "pause": {"true"}}
	err := d.do(ctx, http.MethodPost, "/commit", q, map[string]any{"Labels": labels}, &out)
	return out.ID, err
}

type ImageInfo struct {
	ID       string   `json:"Id"`
	RepoTags []string `json:"RepoTags"`
	Size     int64    `json:"Size"`
	Config   struct {
		Labels map[string]string `json:"Labels"`
		Env    []string          `json:"Env"`
	} `json:"Config"`
}

func (d *Docker) InspectImage(ctx context.Context, ref string) (*ImageInfo, error) {
	var ii ImageInfo
	if err := d.do(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil, &ii); err != nil {
		return nil, err
	}
	return &ii, nil
}

type ImageSummary struct {
	ID       string            `json:"Id"`
	RepoTags []string          `json:"RepoTags"`
	Size     int64             `json:"Size"`
	Labels   map[string]string `json:"Labels"`
	Created  int64             `json:"Created"`
}

func (d *Docker) ListImages(ctx context.Context, label string) ([]ImageSummary, error) {
	f, _ := json.Marshal(map[string][]string{"label": {label}})
	var out []ImageSummary
	err := d.do(ctx, http.MethodGet, "/images/json", url.Values{"filters": {string(f)}}, nil, &out)
	return out, err
}

func (d *Docker) RemoveImage(ctx context.Context, ref string) error {
	err := d.do(ctx, http.MethodDelete, "/images/"+ref, url.Values{"noprune": {"false"}}, nil, nil)
	if IsDockerStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

func (d *Docker) EnsureNetwork(ctx context.Context, name, subnet, bridge string) error {
	var nets []struct {
		Name string `json:"Name"`
	}
	f, _ := json.Marshal(map[string][]string{"name": {name}})
	if err := d.do(ctx, http.MethodGet, "/networks", url.Values{"filters": {string(f)}}, nil, &nets); err != nil {
		return err
	}
	for _, n := range nets {
		if n.Name == name {
			return nil
		}
	}
	body := map[string]any{
		"Name":   name,
		"Driver": "bridge",
		"IPAM":   map[string]any{"Config": []map[string]string{{"Subnet": subnet}}},
		"Options": map[string]string{
			"com.docker.network.bridge.name":                 bridge,
			"com.docker.network.bridge.enable_icc":           "false",
			"com.docker.network.bridge.enable_ip_masquerade": "true",
		},
		"EnableIPv6": false,
		"Labels":     map[string]string{"e2b.managed": "1"},
	}
	return d.do(ctx, http.MethodPost, "/networks/create", nil, body, nil)
}

// Logs returns the last lines of a container's stdout/stderr, with docker timestamps.
func (d *Docker) Logs(ctx context.Context, id string, tail int) ([]string, error) {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {fmt.Sprint(tail)}}
	resp, err := d.raw(ctx, http.MethodGet, "/containers/"+id+"/logs", q, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, &DockerError{Status: resp.StatusCode, Message: "logs"}
	}
	var lines []string
	hdr := make([]byte, 8)
	var buf bytes.Buffer
	for {
		if _, err := io.ReadFull(resp.Body, hdr); err != nil {
			break
		}
		n := binary.BigEndian.Uint32(hdr[4:])
		if _, err := io.CopyN(&buf, resp.Body, int64(n)); err != nil {
			break
		}
	}
	for _, l := range bytes.Split(buf.Bytes(), []byte{'\n'}) {
		if len(l) > 0 {
			lines = append(lines, string(l))
		}
	}
	return lines, nil
}

type DiskUsage struct {
	LayersSize int64 `json:"LayersSize"`
	Images     []struct {
		ID         string   `json:"Id"`
		RepoTags   []string `json:"RepoTags"`
		Size       int64    `json:"Size"`
		SharedSize int64    `json:"SharedSize"`
		Containers int      `json:"Containers"`
	} `json:"Images"`
}

func (d *Docker) DiskUsage(ctx context.Context) (*DiskUsage, error) {
	var du DiskUsage
	err := d.do(ctx, http.MethodGet, "/system/df", url.Values{"type": {"image"}}, nil, &du)
	return &du, err
}

type Stats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs  uint64 `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

func (d *Docker) Stats(ctx context.Context, id string) (*Stats, error) {
	var st Stats
	err := d.do(ctx, http.MethodGet, "/containers/"+id+"/stats", url.Values{"stream": {"false"}}, nil, &st)
	return &st, err
}

// SizeRw returns the size of the container's writable layer in bytes.
func (d *Docker) SizeRw(ctx context.Context, id string) (int64, error) {
	var out struct {
		SizeRw int64 `json:"SizeRw"`
	}
	err := d.do(ctx, http.MethodGet, "/containers/"+id+"/json", url.Values{"size": {"1"}}, nil, &out)
	return out.SizeRw, err
}

func (d *Docker) ForceUntag(ctx context.Context, ref string) error {
	err := d.do(ctx, http.MethodDelete, "/images/"+ref, url.Values{"force": {"1"}, "noprune": {"false"}}, nil, nil)
	if IsDockerStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}
