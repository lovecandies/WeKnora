package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/stretchr/testify/require"
)

func TestDockerCreateSnapshotTagsASkillImage(t *testing.T) {
	engine := newFakeDockerEngine()
	docker := newTestDockerClient(t, engine)

	ref, err := docker.CreateSnapshot(context.Background(), "container-1", "weknora-sk-cfg1-g1")
	require.NoError(t, err)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", ref.ID)
	require.Len(t, engine.committed, 1)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", engine.committed[0].Reference)
	require.False(t, engine.committed[0].NoPause,
		"the Engine must pause the container for the duration of the commit")
	require.Contains(t, engine.committed[0].Changes, "LABEL "+dockerSkillSnapshotLabel+"=true")
	require.Contains(t, engine.committed[0].Changes,
		"LABEL "+dockerSkillSnapshotSourceLabel+"=container-1")
}

func TestDockerCreateSnapshotRejectsEmptySandboxID(t *testing.T) {
	_, err := newTestDockerClient(t, newFakeDockerEngine()).
		CreateSnapshot(context.Background(), "  ", "n")
	require.True(t, IsRemoteInvalidRequest(err))
}

func TestDockerDeleteSnapshotTreatsMissingAsSuccess(t *testing.T) {
	err := newTestDockerClient(t, newFakeDockerEngine()).
		DeleteSnapshot(context.Background(), "weknora-skill/missing")
	require.NoError(t, err)
}

func TestDockerDeleteSnapshotRejectsEmptySnapshotID(t *testing.T) {
	err := newTestDockerClient(t, newFakeDockerEngine()).
		DeleteSnapshot(context.Background(), "  ")
	require.True(t, IsRemoteInvalidRequest(err))
}

func TestDockerSnapshotRoundTripAndListFilter(t *testing.T) {
	engine := newFakeDockerEngine()
	docker := newTestDockerClient(t, engine)
	ctx := context.Background()

	first, err := docker.CreateSnapshot(ctx, "container-a", "weknora-sk-a-g1")
	require.NoError(t, err)
	second, err := docker.CreateSnapshot(ctx, "container-a", "weknora-sk-a-g2")
	require.NoError(t, err)
	_, err = docker.CreateSnapshot(ctx, "container-b", "weknora-sk-b-g1")
	require.NoError(t, err)

	all, err := docker.ListSnapshots(ctx, "")
	require.NoError(t, err)
	require.Len(t, all, 3)

	fromA, err := docker.ListSnapshots(ctx, "container-a")
	require.NoError(t, err)
	require.Len(t, fromA, 2)
	ids := map[string]struct{}{fromA[0].ID: {}, fromA[1].ID: {}}
	require.Contains(t, ids, first.ID)
	require.Contains(t, ids, second.ID)

	require.NoError(t, docker.DeleteSnapshot(ctx, first.ID))
	require.NoError(t, docker.DeleteSnapshot(ctx, first.ID), "deleting twice must stay idempotent")

	fromA, err = docker.ListSnapshots(ctx, "container-a")
	require.NoError(t, err)
	require.Len(t, fromA, 1)
	require.Equal(t, second.ID, fromA[0].ID)
}

// Each generation is committed from a container started off the previous one,
// so untagging one alone frees nothing while its descendant lives. Without
// noprune=0 the layers of a fully retired chain would stay on disk forever.
func TestDockerDeleteSnapshotPrunesUntaggedAncestors(t *testing.T) {
	engine := newFakeDockerEngine()
	docker := newTestDockerClient(t, engine)

	ref, err := docker.CreateSnapshot(context.Background(), "container-a", "weknora-sk-a-g1")
	require.NoError(t, err)
	require.NoError(t, docker.DeleteSnapshot(context.Background(), ref.ID))

	require.True(t, engine.removeImageOptions[0].PruneChildren,
		"a delete that keeps untagged parents can never reclaim a retired chain")
	require.False(t, engine.removeImageOptions[0].Force,
		"force-remove would untag an image a live session container still holds")
}

// A skill snapshot the ledger cannot name is unreachable: snapshots are always
// addressed by the tag CreateSnapshot mints, never by digest.
func TestDockerDeleteSnapshotSweepsUntaggedSkillImages(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.images = []image.Summary{
		{
			ID:       "sha256:retired",
			RepoTags: []string{"weknora-skill/weknora-sk-a-g1:latest"},
			Labels:   map[string]string{dockerSkillSnapshotLabel: "true"},
		},
		{
			ID:       "sha256:orphan",
			RepoTags: []string{"<none>:<none>"},
			Labels:   map[string]string{dockerSkillSnapshotLabel: "true"},
		},
		{
			ID:       "sha256:live",
			RepoTags: []string{"weknora-skill/weknora-sk-a-g2:latest"},
			Labels:   map[string]string{dockerSkillSnapshotLabel: "true"},
		},
		{
			ID:       "sha256:base",
			RepoTags: []string{"weknora/sandbox:test"},
			Labels:   map[string]string{dockerTemplateLabel: "true"},
		},
	}
	docker := newTestDockerClient(t, engine)

	require.NoError(t, docker.DeleteSnapshot(
		context.Background(), "weknora-skill/weknora-sk-a-g1"))

	require.Equal(t,
		[]string{"weknora-skill/weknora-sk-a-g1", "sha256:orphan"},
		engine.removedImages,
		"the sweep must take the untagged snapshot and nothing that is still named")
}

func TestDockerDeleteSnapshotSweepsUntaggedForkImages(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.images = []image.Summary{
		{
			ID:       "sha256:retired-fork",
			RepoTags: []string{DockerForkSnapshotRepo + "/fork-a:latest"},
			Labels:   map[string]string{dockerForkSnapshotLabel: "true"},
		},
		{
			ID:       "sha256:orphan-fork",
			RepoTags: []string{"<none>:<none>"},
			Labels:   map[string]string{dockerForkSnapshotLabel: "true"},
		},
		{
			ID:       "sha256:orphan-skill",
			RepoTags: []string{"<none>:<none>"},
			Labels:   map[string]string{dockerSkillSnapshotLabel: "true"},
		},
		{
			ID:       "sha256:live-fork",
			RepoTags: []string{DockerForkSnapshotRepo + "/fork-b:latest"},
			Labels:   map[string]string{dockerForkSnapshotLabel: "true"},
		},
	}
	docker := newTestDockerClient(t, engine)

	require.NoError(t, docker.DeleteSnapshot(
		context.Background(), DockerForkSnapshotRepo+"/fork-a"))

	require.Equal(t,
		[]string{DockerForkSnapshotRepo + "/fork-a", "sha256:orphan-fork"},
		engine.removedImages,
		"a fork delete must not sweep skill images")
}

func TestDockerDeleteSnapshotSweepFailureIsNotAnError(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.images = []image.Summary{
		{
			ID:       "sha256:orphan",
			RepoTags: []string{"<none>:<none>"},
			Labels:   map[string]string{dockerSkillSnapshotLabel: "true"},
		},
	}
	engine.imagePresent["weknora-skill/weknora-sk-a-g1"] = true
	engine.listImagesErr = errors.New("daemon busy")
	docker := newTestDockerClient(t, engine)

	require.NoError(t, docker.DeleteSnapshot(
		context.Background(), "weknora-skill/weknora-sk-a-g1"),
		"reclaiming storage must not turn a completed delete into a failure")
}

func TestDockerListTemplatesHidesSkillSnapshots(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.images = []image.Summary{
		{
			ID:       "sha256:base",
			RepoTags: []string{"weknora/sandbox:test"},
			Labels:   map[string]string{dockerTemplateLabel: "true"},
		},
		{
			ID:       "sha256:snap",
			RepoTags: []string{"weknora-skill/weknora-sk-cfg1-g1:latest"},
			Labels:   map[string]string{dockerSkillSnapshotLabel: "true"},
		},
	}
	docker := newTestDockerClient(t, engine)

	templates, err := docker.ListTemplates(context.Background())
	require.NoError(t, err)
	require.Len(t, templates, 1)
	require.Equal(t, "weknora/sandbox:test", templates[0].ID)
}

func TestDockerCreateDoesNotPullAMissingSkillSnapshot(t *testing.T) {
	engine := newFakeDockerEngine()
	docker := newTestDockerClient(t, engine)

	_, err := docker.Create(context.Background(), RemoteCreateRequest{
		TemplateID: "weknora-skill/weknora-sk-cfg1-g1",
	})
	require.True(t, IsRemoteInvalidRequest(err), err)
	require.Empty(t, engine.pulled,
		"a local commit must not be fetched from a registry")
}

func TestDockerCreateForkSnapshotTagsAForkImage(t *testing.T) {
	engine := newFakeDockerEngine()
	docker := newTestDockerClient(t, engine)

	ref, err := docker.CreateForkSnapshot(context.Background(), "container-1", "fork-session-a-1")
	require.NoError(t, err)
	require.Equal(t, DockerForkSnapshotRepo+"/fork-session-a-1", ref.ID)
	require.Len(t, engine.committed, 1)
	require.Equal(t, DockerForkSnapshotRepo+"/fork-session-a-1", engine.committed[0].Reference)
	require.Equal(t, "weknora fork snapshot", engine.committed[0].Comment)
	require.False(t, engine.committed[0].NoPause,
		"the Engine must pause the container for the duration of the commit")
	require.Contains(t, engine.committed[0].Changes, "LABEL "+dockerForkSnapshotLabel+"=true")
	require.Contains(t, engine.committed[0].Changes,
		"LABEL "+dockerForkSnapshotSourceLabel+"=container-1")
}

func TestDockerListTemplatesHidesForkSnapshots(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.images = []image.Summary{
		{
			ID:       "sha256:base",
			RepoTags: []string{"weknora/sandbox:test"},
			Labels:   map[string]string{dockerTemplateLabel: "true"},
		},
		{
			ID:       "sha256:fork",
			RepoTags: []string{DockerForkSnapshotRepo + "/fork-session-a-1:latest"},
			Labels:   map[string]string{dockerForkSnapshotLabel: "true"},
		},
		{
			ID:       "sha256:fork-tag-only",
			RepoTags: []string{DockerForkSnapshotRepo + "/untagged-label:latest"},
		},
	}
	docker := newTestDockerClient(t, engine)

	templates, err := docker.ListTemplates(context.Background())
	require.NoError(t, err)
	require.Len(t, templates, 1)
	require.Equal(t, "weknora/sandbox:test", templates[0].ID)
}

func TestDockerListSnapshotsExcludesForkImages(t *testing.T) {
	engine := newFakeDockerEngine()
	docker := newTestDockerClient(t, engine)
	ctx := context.Background()

	_, err := docker.CreateSnapshot(ctx, "container-1", "weknora-sk-cfg1-g1")
	require.NoError(t, err)
	_, err = docker.CreateForkSnapshot(ctx, "container-1", "fork-session-a-1")
	require.NoError(t, err)

	listed, err := docker.ListSnapshots(ctx, "")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", listed[0].ID)
}

func TestDockerCreateDoesNotPullAMissingForkSnapshot(t *testing.T) {
	engine := newFakeDockerEngine()
	docker := newTestDockerClient(t, engine)

	_, err := docker.Create(context.Background(), RemoteCreateRequest{
		TemplateID: DockerForkSnapshotRepo + "/fork-session-a-1",
	})
	require.True(t, IsRemoteInvalidRequest(err), err)
	require.Empty(t, engine.pulled,
		"a local fork commit must not be fetched from a registry")
}

func TestDockerCreateSnapshotFlattensDeepImageChain(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.createdID = "flatten-container"
	engine.exportBody = "flattened-tar"
	const sourceImage = "sha256:deep-skill-image"
	engine.imageInspect = map[string]image.InspectResponse{
		sourceImage: {RootFS: image.RootFS{
			Layers: make([]string, dockerSnapshotFlattenThreshold),
		}},
	}
	engine.inspect["container-1"] = container.InspectResponse{
		ID:    "container-1",
		Image: sourceImage,
		State: &container.State{Status: container.StateRunning, Running: true},
		Config: &container.Config{
			User:       "0",
			Entrypoint: []string{"/bin/sh", "-c", "exec sleep infinity"},
			Cmd:        []string{},
			WorkingDir: "/workspace",
			Env:        []string{"FOO=bar"},
			Labels:     map[string]string{"user-label": "value"},
		},
	}
	docker := newTestDockerClient(t, engine)

	ref, err := docker.CreateSnapshot(context.Background(), "container-1", "weknora-sk-cfg1-g1")
	require.NoError(t, err)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", ref.ID)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", ref.Names[0])

	require.Equal(t, []string{"container-1"}, engine.exported)
	require.Len(t, engine.imported, 1)
	tempRef := engine.imported[0].ref
	require.True(t, strings.HasPrefix(tempRef, dockerSnapshotTempRepo+"/"), tempRef)
	require.Equal(t, "flattened-tar", string(engine.imported[0].data))

	require.Equal(t, []string{"container-1"}, engine.paused)
	require.Equal(t, []string{"container-1"}, engine.unpaused)

	require.Len(t, engine.created, 1)
	created := engine.created[0]
	require.Equal(t, tempRef, created.Image)
	require.NotNil(t, created.Config)
	require.Equal(t, tempRef, created.Config.Image)
	require.Equal(t, "0", created.Config.User)
	require.Equal(t, []string{"/bin/sh", "-c", "exec sleep infinity"}, created.Config.Entrypoint)
	require.Equal(t, []string{}, created.Config.Cmd)
	require.Equal(t, "/workspace", created.Config.WorkingDir)
	require.Equal(t, []string{"FOO=bar"}, created.Config.Env)
	require.Equal(t, map[string]string{"user-label": "value"}, created.Config.Labels)

	require.Len(t, engine.committed, 1)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", engine.committed[0].Reference)
	require.Contains(t, engine.committed[0].Changes, "LABEL "+dockerSkillSnapshotLabel+"=true")
	require.Contains(t, engine.committed[0].Changes,
		"LABEL "+dockerSkillSnapshotSourceLabel+"=container-1")

	require.Equal(t, []string{"flatten-container"}, engine.removed)
	require.Contains(t, engine.removedImages, tempRef)
	require.NotEmpty(t, engine.removeImageOptions)
	require.True(t, engine.removeImageOptions[len(engine.removeImageOptions)-1].PruneChildren,
		"retiring the temp import tag must not block on the live final snapshot image")
}

func TestDockerCreateForkSnapshotFlattensDeepImageChain(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.createdID = "flatten-container"
	const sourceImage = "sha256:deep-fork-image"
	engine.imageInspect = map[string]image.InspectResponse{
		sourceImage: {RootFS: image.RootFS{
			Layers: make([]string, dockerSnapshotFlattenThreshold),
		}},
	}
	engine.inspect["container-1"] = container.InspectResponse{
		ID:    "container-1",
		Image: sourceImage,
		State: &container.State{Status: container.StateRunning, Running: true},
	}
	docker := newTestDockerClient(t, engine)

	ref, err := docker.CreateForkSnapshot(context.Background(), "container-1", "fork-session-a-1")
	require.NoError(t, err)
	require.Equal(t, DockerForkSnapshotRepo+"/fork-session-a-1", ref.ID)
	require.Len(t, engine.committed, 1)
	require.Equal(t, DockerForkSnapshotRepo+"/fork-session-a-1", engine.committed[0].Reference)
	require.Contains(t, engine.committed[0].Changes, "LABEL "+dockerForkSnapshotLabel+"=true")
	require.Contains(t, engine.committed[0].Changes,
		"LABEL "+dockerForkSnapshotSourceLabel+"=container-1")
}

func TestDockerCreateSnapshotBelowFlattenThresholdKeepsFastCommit(t *testing.T) {
	engine := newFakeDockerEngine()
	const sourceImage = "sha256:shallow-skill-image"
	engine.imageInspect = map[string]image.InspectResponse{
		sourceImage: {RootFS: image.RootFS{
			Layers: make([]string, dockerSnapshotFlattenThreshold-1),
		}},
	}
	engine.inspect["container-1"] = container.InspectResponse{
		ID:    "container-1",
		Image: sourceImage,
		State: &container.State{Status: container.StateRunning, Running: true},
	}
	docker := newTestDockerClient(t, engine)

	ref, err := docker.CreateSnapshot(context.Background(), "container-1", "weknora-sk-cfg1-g1")
	require.NoError(t, err)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", ref.ID)
	require.Len(t, engine.committed, 1)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", engine.committed[0].Reference)
	require.Empty(t, engine.exported)
	require.Empty(t, engine.imported)
	require.Empty(t, engine.paused)
	require.Empty(t, engine.created)
}

func TestDockerCreateSnapshotFlattensAfterMaxDepthFailure(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.createdID = "flatten-container"
	engine.commitErrOnce = errors.New("Error response from daemon: max depth exceeded")
	const sourceImage = "sha256:shallow-skill-image"
	engine.inspect["container-1"] = container.InspectResponse{
		ID:    "container-1",
		Image: sourceImage,
		State: &container.State{Status: container.StateRunning, Running: true},
	}
	docker := newTestDockerClient(t, engine)

	ref, err := docker.CreateSnapshot(context.Background(), "container-1", "weknora-sk-cfg1-g1")
	require.NoError(t, err)
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", ref.ID)
	require.Len(t, engine.committed, 2, "first commit fails, flattened replacement commit succeeds")
	require.Equal(t, "weknora-skill/weknora-sk-cfg1-g1", engine.committed[1].Reference)
	require.Equal(t, []string{"container-1"}, engine.exported)
	require.Len(t, engine.imported, 1)
	require.Equal(t, []string{"container-1"}, engine.paused)
	require.Equal(t, []string{"container-1"}, engine.unpaused)
	require.Equal(t, []string{"flatten-container"}, engine.removed)
}

func TestDockerCreateSnapshotFlattenErrorUnpausesContainer(t *testing.T) {
	engine := newFakeDockerEngine()
	engine.exportErr = errors.New("export failed")
	const sourceImage = "sha256:deep-skill-image"
	engine.imageInspect = map[string]image.InspectResponse{
		sourceImage: {RootFS: image.RootFS{
			Layers: make([]string, dockerSnapshotFlattenThreshold),
		}},
	}
	engine.inspect["container-1"] = container.InspectResponse{
		ID:    "container-1",
		Image: sourceImage,
		State: &container.State{Status: container.StateRunning, Running: true},
	}
	docker := newTestDockerClient(t, engine)

	_, err := docker.CreateSnapshot(context.Background(), "container-1", "weknora-sk-cfg1-g1")
	require.Error(t, err)
	require.Empty(t, engine.committed)
	require.Equal(t, []string{"container-1"}, engine.paused)
	require.Equal(t, []string{"container-1"}, engine.unpaused)
	require.Empty(t, engine.created)
}

func TestDockerSanitizeImageName(t *testing.T) {
	require.Equal(t, "weknora-sk-cfg1-g1", dockerSanitizeImageName("weknora-sk-cfg1-g1"))
	require.Equal(t, "abc-def", dockerSanitizeImageName("ABC_DEF"))
	require.Equal(t, "snap", dockerSanitizeImageName("--snap--"))
	require.Empty(t, dockerSanitizeImageName("***"))
}
