package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A project can bring its own base image (TON-610). Only services with Capabilities.Images can start one. An E2B template is no
// image: its names also cover the snapshots of other workspaces, so a project can't choose one.

// environmentReader is the part of the database that knows a project's environment.
type environmentReader interface {
	GetEnvironmentByProject(ctx context.Context, projectID string) (machines.Environment, error)
}

// projectImage is the project's own base image, "" without one.
func (s *Service) projectImage(ctx context.Context, projectID string) string {
	r, ok := s.db.(environmentReader)
	if !ok || projectID == "" {
		return ""
	}
	env, err := r.GetEnvironmentByProject(ctx, projectID)
	if err != nil {
		return ""
	}
	if image := strings.TrimSpace(env.Spec.Image); machines.ValidImage(image) {
		return image
	}
	return ""
}

// ImageHere is image, or "" when no service here can start one: then every sandbox and snapshot has the default.
func (s *Service) ImageHere(image string) string {
	for _, e := range s.entries() {
		if e != nil && e.row.Enabled && e.driver != nil && s.startsImages(e) {
			return image
		}
	}
	return ""
}

// startsImages reports whether e can start images. A provider that is away and hasn't answered since the server started counts
// as it was at the last check: else its projects would change to the default image, and their snapshots would be built again.
func (s *Service) startsImages(e *svcEntry) bool {
	can := e.driver.Capabilities().Images
	if l, ok := e.driver.(CapabilityLearner); !ok || l.Learned() {
		return can
	}
	s.mu.Lock()
	stored := e.row.Capabilities
	s.mu.Unlock()
	var last protocol.CloudProviderInfo
	return json.Unmarshal(stored, &last) == nil && last.Images
}

// imageCreateTime is how long a create with a project's own image may take: the provider may have to pull it first.
const imageCreateTime = 12 * time.Minute

// keepCreateOpen tells the sweeps of every server that this one still waits for the answer to a create, until ctx ends.
func (s *Service) keepCreateOpen(ctx context.Context, id string) {
	t := time.NewTicker(max(s.cfg.StuckAfter/3, 10*time.Millisecond))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.db.TouchCreatingCloudSandbox(ctx, id); err != nil && ctx.Err() == nil {
				s.logf("cloud: say that the create of %s goes on: %v", id, err)
			}
		}
	}
}

// refusesImage reports whether a create with an image was clearly refused, because of the image or for a reason that the provider
// doesn't name. An answer that leaves open whether there is a sandbox is no refusal.
func refusesImage(err error) bool {
	var pe *ProviderError
	return errors.Is(err, ErrImage) || errors.As(err, &pe) && pe.Kind == nil && !unclear(err)
}

// withImages puts the services that can start image before the others, each part in its order.
func (s *Service) withImages(image string, all []*svcEntry) []*svcEntry {
	if image == "" {
		return all
	}
	var can, not []*svcEntry
	for _, e := range all {
		if s.startsImages(e) {
			can = append(can, e)
		} else {
			not = append(not, e)
		}
	}
	return append(can, not...)
}

// openConfig checks the address and the image of a service with the open protocol.
func (s *Service) openConfig(in protocol.CloudServiceOpenConfig) ([]byte, error) {
	if s.checkProviderURL == nil {
		return nil, errors.New("custom providers can't be configured on this server")
	}
	address, err := s.checkProviderURL(in.URL)
	if err != nil {
		return nil, err
	}
	image := strings.TrimSpace(in.Image)
	if image != "" && !machines.ValidImage(image) {
		return nil, fmt.Errorf("%q is not the name of an image", image)
	}
	return json.Marshal(protocol.CloudServiceOpenConfig{URL: address, Image: image})
}
