package sandbox

import (
	"context"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/google/uuid"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/client"

	"github.com/Tencent/WeKnora/internal/logger"
)

const (
	// dockerSkillSnapshotRepo is the local image namespace every skill
	// snapshot is committed into. It is not a registry path: these tags are
	// never pulled, and ListTemplates hides anything under it so an admin
	// cannot pick a baked skill image as the config's base template.
	dockerSkillSnapshotRepo = "weknora-skill"

	dockerSkillSnapshotLabel       = "com.weknora.sandbox.skill-snapshot"
	dockerSkillSnapshotSourceLabel = "com.weknora.sandbox.skill-snapshot-source"

	// DockerForkSnapshotRepo is the local image namespace for session-fork
	// snapshots. It is deliberately separate from dockerSkillSnapshotRepo: the
	// skill reaper prunes by the skill namespace and labels, and letting fork
	// snapshots share them would have each reaper collecting the other's
	// images.
	DockerForkSnapshotRepo = "weknora-fork"

	dockerForkSnapshotLabel       = "com.weknora.sandbox.fork-snapshot"
	dockerForkSnapshotSourceLabel = "com.weknora.sandbox.fork-snapshot-source"

	// dockerSnapshotFlattenThreshold keeps an image chain well below the
	// overlay2 128-layer limit. Flattening exports and imports the complete
	// filesystem, so it is reserved for snapshots that have grown deep enough
	// to threaten future skill operations. The rebuilt image has only a couple
	// of layers, resetting the chain while preserving the container config.
	dockerSnapshotFlattenThreshold = 64
	// dockerSnapshotTempRepo names the short-lived image created while
	// rebuilding a flattened snapshot. It is outside the snapshot namespaces
	// and is removed after the final snapshot commit.
	dockerSnapshotTempRepo = "weknora-snapshot-tmp"
)

// CreateSnapshot commits the container's filesystem into a tagged local image.
//
// The Engine pauses the container for the duration of the commit unless we
// opt out (we do not): that is the same "provider pauses while snapshotting"
// contract Cube and E2B honour. The resulting tag is a template ID — Create
// accepts it as RemoteCreateRequest.TemplateID — so the skill install path
// needs no Docker-specific branch past this adapter.
func (c *DockerRemoteClient) CreateSnapshot(
	ctx context.Context, sandboxID string, name string,
) (RemoteSnapshotRef, error) {
	id := strings.TrimSpace(sandboxID)
	if id == "" {
		return RemoteSnapshotRef{}, dockerInvalidRequest("CreateSnapshot", "sandbox ID is required")
	}
	return c.commitSnapshot(
		ctx, id, name,
		dockerSkillSnapshotRepo,
		"weknora skill snapshot",
		dockerSkillSnapshotLabel,
		dockerSkillSnapshotSourceLabel,
		"CreateSnapshot",
	)
}

// CreateForkSnapshot commits the container into the fork image namespace.
// Same shape as CreateSnapshot; a different repo and labels keep the skill
// reaper from collecting (or being collected by) session-fork images.
func (c *DockerRemoteClient) CreateForkSnapshot(
	ctx context.Context, sandboxID string, name string,
) (RemoteSnapshotRef, error) {
	id := strings.TrimSpace(sandboxID)
	if id == "" {
		return RemoteSnapshotRef{}, dockerInvalidRequest("CreateForkSnapshot", "sandbox ID is required")
	}
	return c.commitSnapshot(
		ctx, id, name,
		DockerForkSnapshotRepo,
		"weknora fork snapshot",
		dockerForkSnapshotLabel,
		dockerForkSnapshotSourceLabel,
		"CreateForkSnapshot",
	)
}

func (c *DockerRemoteClient) commitSnapshot(
	ctx context.Context,
	sandboxID, name, repo, comment, label, sourceLabel, op string,
) (RemoteSnapshotRef, error) {
	reference, err := dockerSnapshotReference(repo, name, sandboxID, op)
	if err != nil {
		return RemoteSnapshotRef{}, err
	}
	changes := []string{
		"LABEL " + label + "=true",
		"LABEL " + sourceLabel + "=" + sandboxID,
	}

	// Every commit adds a layer on top of the container's image. Long-lived
	// skill sandboxes eventually hit Docker overlay2's max depth (128), after
	// which every skill operation fails permanently. Rebuild the filesystem
	// into a flat image before that happens so the chain cannot grow without
	// bound. The normal path stays a fast commit for shallow chains.
	if c.shouldFlattenSnapshot(ctx, sandboxID) {
		if err := c.flattenSnapshot(ctx, sandboxID, reference, comment, changes); err != nil {
			return RemoteSnapshotRef{}, dockerError(op, fmt.Errorf("flatten snapshot: %w", err))
		}
		return dockerCommittedSnapshotRef(reference), nil
	}

	committed, err := c.api.ContainerCommit(ctx, sandboxID, client.ContainerCommitOptions{
		Reference: reference,
		Comment:   comment,
		Changes:   changes,
	})
	if err != nil {
		// An older snapshot may already be at the limit (or the inspect above
		// may have failed). Recover by flattening instead of leaving the skill
		// impossible to update.
		if dockerMaxDepthExceeded(err) {
			if flattenErr := c.flattenSnapshot(ctx, sandboxID, reference, comment, changes); flattenErr == nil {
				return dockerCommittedSnapshotRef(reference), nil
			} else {
				logger.Warnf(ctx, "[Docker] snapshot %s exceeded max depth and flatten failed: %v",
					reference, flattenErr)
			}
		}
		return RemoteSnapshotRef{}, dockerError(op, err)
	}
	if strings.TrimSpace(committed.ID) == "" {
		return RemoteSnapshotRef{}, dockerInvalidRequest(op, "provider returned an empty snapshot ID")
	}
	return dockerCommittedSnapshotRef(reference), nil
}

func dockerCommittedSnapshotRef(reference string) RemoteSnapshotRef {
	canonical := dockerCanonicalSnapshotID(reference)
	return RemoteSnapshotRef{ID: canonical, Names: []string{canonical}}
}

func dockerMaxDepthExceeded(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "max depth exceeded")
}

func (c *DockerRemoteClient) shouldFlattenSnapshot(ctx context.Context, sandboxID string) bool {
	inspected, err := c.api.ContainerInspect(ctx, sandboxID, client.ContainerInspectOptions{})
	if err != nil {
		return false
	}
	return c.dockerImageLayerCount(ctx, inspected.Container.Image) >= dockerSnapshotFlattenThreshold
}

func (c *DockerRemoteClient) dockerImageLayerCount(ctx context.Context, imageID string) int {
	imageID = strings.TrimSpace(imageID)
	if imageID == "" {
		return 0
	}
	inspected, err := c.api.ImageInspect(ctx, imageID)
	if err != nil {
		return 0
	}
	return len(inspected.RootFS.Layers)
}

// flattenSnapshot rebuilds a container filesystem as a fresh image without the
// ancestor layer chain. Docker has no squash endpoint, so export the paused
// container's merged rootfs, import it as a single-layer image, and commit a
// short-lived container carrying the original container configuration to the
// final snapshot tag. The temporary container and image are cleaned up on every
// exit path.
func (c *DockerRemoteClient) flattenSnapshot(
	ctx context.Context,
	sandboxID, reference, comment string,
	changes []string,
) error {
	inspected, err := c.api.ContainerInspect(ctx, sandboxID, client.ContainerInspectOptions{})
	if err != nil {
		return fmt.Errorf("inspect container: %w", err)
	}
	containerInfo := inspected.Container

	pausedByUs := false
	if state := containerInfo.State; state != nil && state.Running && !state.Paused {
		if _, err := c.api.ContainerPause(ctx, sandboxID, client.ContainerPauseOptions{}); err != nil {
			return fmt.Errorf("pause container: %w", err)
		}
		pausedByUs = true
	}
	unpause := func() error {
		if !pausedByUs {
			return nil
		}
		cleanupCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), remoteCleanupTimeout,
		)
		defer cancel()
		if _, err := c.api.ContainerUnpause(
			cleanupCtx, sandboxID, client.ContainerUnpauseOptions{},
		); err != nil {
			return err
		}
		pausedByUs = false
		return nil
	}
	defer func() {
		if err := unpause(); err != nil {
			logger.Warnf(ctx, "[Docker] flatten snapshot: failed to unpause container %s: %v",
				sandboxID, err)
		}
	}()

	tempRef := dockerSnapshotTempRepo + "/" + uuid.NewString()
	tempContainerID := ""
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), remoteCleanupTimeout,
		)
		defer cancel()
		if tempContainerID != "" {
			_, _ = c.api.ContainerRemove(cleanupCtx, tempContainerID,
				client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		}
		// The final snapshot is tagged; only the temporary import tag/parent
		// should be retired. PruneChildren lets the daemon drop the now
		// untagged import image while retaining layers the final snapshot
		// still references.
		_, _ = c.api.ImageRemove(cleanupCtx, tempRef, client.ImageRemoveOptions{PruneChildren: true})
	}()

	exported, err := c.api.ContainerExport(ctx, sandboxID, client.ContainerExportOptions{})
	if err != nil {
		return fmt.Errorf("export container: %w", err)
	}
	defer func() { _ = exported.Close() }()

	imported, err := c.api.ImageImport(
		ctx,
		client.ImageImportSource{Source: exported, SourceName: "-"},
		tempRef,
		client.ImageImportOptions{Message: comment},
	)
	if err != nil {
		return fmt.Errorf("import flattened filesystem: %w", err)
	}
	if imported != nil {
		_, copyErr := io.Copy(io.Discard, imported)
		closeErr := imported.Close()
		if copyErr != nil {
			return fmt.Errorf("read import response: %w", copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close import response: %w", closeErr)
		}
	}
	// The export stream is complete; resume the sandbox before doing the
	// remaining image work.
	if err := unpause(); err != nil {
		return fmt.Errorf("unpause container: %w", err)
	}

	if _, err := c.api.ImageInspect(ctx, tempRef); err != nil {
		return fmt.Errorf("imported snapshot image is unavailable: %w", err)
	}

	config := &containertypes.Config{Image: tempRef}
	if containerInfo.Config != nil {
		copied := *containerInfo.Config
		copied.Image = tempRef
		config = &copied
	}
	created, err := c.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Image:  tempRef,
		Config: config,
	})
	if err != nil {
		return fmt.Errorf("create snapshot config container: %w", err)
	}
	tempContainerID = strings.TrimSpace(created.ID)
	if tempContainerID == "" {
		return fmt.Errorf("create snapshot config container returned an empty ID")
	}
	committed, err := c.api.ContainerCommit(ctx, tempContainerID, client.ContainerCommitOptions{
		Reference: reference,
		Comment:   comment,
		Changes:   changes,
	})
	if err != nil {
		return fmt.Errorf("commit flattened snapshot: %w", err)
	}
	if strings.TrimSpace(committed.ID) == "" {
		return fmt.Errorf("commit flattened snapshot returned an empty ID")
	}
	return nil
}

// DeleteSnapshot removes a committed skill image. A missing image is success:
// the reaper and the install-compensation path both retry deletes.
//
// PruneChildren is what makes the delete reclaim anything. Each generation is
// committed from a container started off the previous one, so generation N+1
// holds generation N's layers as ancestors. Untagging N alone therefore frees
// nothing while N+1 exists — which is correct and unavoidable — but the layers
// of a chain whose every tag has been retired would stay on disk forever
// without this, because the Go client defaults to noprune. Layers a live image
// still references are refcounted by the daemon, so cascading here cannot take
// the current image's storage out from under it.
func (c *DockerRemoteClient) DeleteSnapshot(ctx context.Context, snapshotID string) error {
	id := strings.TrimSpace(snapshotID)
	if id == "" {
		return dockerInvalidRequest("DeleteSnapshot", "snapshot ID is required")
	}
	_, err := c.api.ImageRemove(ctx, id, client.ImageRemoveOptions{
		PruneChildren: true,
	})
	if err != nil {
		normalized := dockerError("DeleteSnapshot", err)
		if IsRemoteNotFound(normalized) {
			return nil
		}
		return normalized
	}
	if dockerIsForkSnapshotRef(id) {
		c.pruneDanglingForkImages(ctx)
	} else {
		c.pruneDanglingSkillImages(ctx)
	}
	return nil
}

// pruneDanglingSkillImages drops skill-snapshot images that no longer carry a
// tag. Nothing can boot one: the ledger addresses snapshots by the tag minted
// in CreateSnapshot and never by digest, so an untagged one is unreachable by
// construction. They are left behind by a commit whose ledger write or pointer
// switch failed, and by every delete that ran before PruneChildren was set.
//
// Best effort by nature — reclaiming storage must never turn a successful
// delete into a failed one. An image a container still holds comes back as a
// conflict and is skipped; the next pass retries once that container is gone.
func (c *DockerRemoteClient) pruneDanglingSkillImages(ctx context.Context) {
	listed, err := c.api.ImageList(ctx, client.ImageListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", dockerSkillSnapshotLabel+"=true"),
	})
	if err != nil {
		return
	}
	for _, item := range listed.Items {
		if !dockerImageIsSkillSnapshot(item) || dockerImageHasTag(item) {
			continue
		}
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		_, _ = c.api.ImageRemove(ctx, id, client.ImageRemoveOptions{PruneChildren: true})
	}
}

// pruneDanglingForkImages drops untagged fork-snapshot images. Same rationale
// as pruneDanglingSkillImages; the filter is the fork label so a skill delete
// cannot sweep a live fork image and vice versa.
func (c *DockerRemoteClient) pruneDanglingForkImages(ctx context.Context) {
	listed, err := c.api.ImageList(ctx, client.ImageListOptions{
		All:     true,
		Filters: client.Filters{}.Add("label", dockerForkSnapshotLabel+"=true"),
	})
	if err != nil {
		return
	}
	for _, item := range listed.Items {
		if !dockerImageIsForkSnapshot(item) || dockerImageHasTag(item) {
			continue
		}
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		_, _ = c.api.ImageRemove(ctx, id, client.ImageRemoveOptions{PruneChildren: true})
	}
}

func dockerImageHasTag(item image.Summary) bool {
	for _, tag := range item.RepoTags {
		if strings.TrimSpace(tag) != "" && tag != "<none>:<none>" {
			return true
		}
	}
	return false
}

// ListSnapshots returns skill-snapshot images on this daemon. An empty
// sandboxID lists every skill snapshot; a non-empty one keeps those committed
// from that container.
func (c *DockerRemoteClient) ListSnapshots(
	ctx context.Context, sandboxID string,
) ([]RemoteSnapshotRef, error) {
	filters := client.Filters{}.Add("label", dockerSkillSnapshotLabel+"=true")
	if src := strings.TrimSpace(sandboxID); src != "" {
		filters = filters.Add("label", dockerSkillSnapshotSourceLabel+"="+src)
	}
	listed, err := c.api.ImageList(ctx, client.ImageListOptions{All: true, Filters: filters})
	if err != nil {
		return nil, dockerError("ListSnapshots", err)
	}

	wantSource := strings.TrimSpace(sandboxID)
	out := make([]RemoteSnapshotRef, 0, len(listed.Items))
	for _, item := range listed.Items {
		if !dockerImageIsSkillSnapshot(item) {
			continue
		}
		if wantSource != "" && item.Labels[dockerSkillSnapshotSourceLabel] != wantSource {
			continue
		}
		out = append(out, dockerSnapshotRef(item))
	}
	return out, nil
}

func dockerImageIsSkillSnapshot(item image.Summary) bool {
	if item.Labels[dockerSkillSnapshotLabel] == "true" {
		return true
	}
	for _, tag := range item.RepoTags {
		if dockerIsSkillSnapshotRef(tag) {
			return true
		}
	}
	return false
}

func dockerImageIsForkSnapshot(item image.Summary) bool {
	if item.Labels[dockerForkSnapshotLabel] == "true" {
		return true
	}
	for _, tag := range item.RepoTags {
		if dockerIsForkSnapshotRef(tag) {
			return true
		}
	}
	return false
}

func dockerIsSkillSnapshotRef(ref string) bool {
	return dockerIsRepoSnapshotRef(ref, dockerSkillSnapshotRepo)
}

func dockerIsForkSnapshotRef(ref string) bool {
	return dockerIsRepoSnapshotRef(ref, DockerForkSnapshotRepo)
}

func dockerIsLocalSnapshotRef(ref string) bool {
	return dockerIsSkillSnapshotRef(ref) || dockerIsForkSnapshotRef(ref)
}

func dockerIsRepoSnapshotRef(ref, repo string) bool {
	trimmed := strings.TrimSpace(ref)
	prefix := repo + "/"
	if strings.HasPrefix(trimmed, prefix) {
		return true
	}
	// ImageList sometimes returns the docker.io/ prefix. The tag we mint
	// never has a registry, so this is only a listing alias.
	return strings.HasPrefix(trimmed, "docker.io/"+prefix)
}

func dockerSnapshotRef(item image.Summary) RemoteSnapshotRef {
	names := make([]string, 0, len(item.RepoTags))
	id := strings.TrimSpace(item.ID)
	for _, tag := range item.RepoTags {
		if tag == "" || tag == "<none>:<none>" {
			continue
		}
		canonical := dockerCanonicalSnapshotID(tag)
		names = append(names, canonical)
		if dockerIsSkillSnapshotRef(canonical) && (id == "" || !dockerIsSkillSnapshotRef(id)) {
			id = canonical
		}
	}
	if id == "" && len(names) > 0 {
		id = names[0]
	}
	return RemoteSnapshotRef{ID: id, Names: names}
}

func dockerCanonicalSnapshotID(ref string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(ref), "docker.io/")
	return strings.TrimSuffix(trimmed, ":latest")
}

func dockerSnapshotReference(repo, name, sandboxID, op string) (string, error) {
	base := dockerSanitizeImageName(name)
	if base == "" {
		base = dockerSanitizeImageName(sandboxID)
	}
	if base == "" {
		return "", dockerInvalidRequest(op, "snapshot name is required")
	}
	return repo + "/" + base, nil
}

// dockerSanitizeImageName maps an install-generated snapshot name onto a
// single Docker path component: lowercase [a-z0-9] with interior - separators.
func dockerSanitizeImageName(raw string) string {
	var b strings.Builder
	lastSep := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastSep = false
		case r == '.' || r == '_' || r == '-':
			if lastSep || b.Len() == 0 {
				continue
			}
			b.WriteByte('-')
			lastSep = true
		}
	}
	out := strings.Trim(b.String(), "-")
	const maxName = 80
	if len(out) > maxName {
		out = strings.Trim(out[:maxName], "-")
	}
	return out
}

var _ forkSnapshotCreator = (*DockerRemoteClient)(nil)
