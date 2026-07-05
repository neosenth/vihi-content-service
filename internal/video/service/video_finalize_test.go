package service

import (
	"testing"

	"git.xsenth.com/neosenth/vihi-content-service/internal/video/models"
)

func TestReadyFilesContainMasterManifest(t *testing.T) {
	t.Parallel()

	files := []*models.VideoFile{
		{
			FileType:         models.FileTypeHLS,
			S3Key:            "videos/u/v/hls/master.m3u8",
			ProcessingStatus: models.ProcessingStatusCompleted,
		},
		{
			FileType:         models.FileTypeThumbnail,
			S3Key:            "videos/u/v/thumb.jpg",
			ProcessingStatus: models.ProcessingStatusCompleted,
		},
	}

	if !readyFilesContainMasterManifest(files) {
		t.Fatal("expected master manifest to be detected")
	}
}

func TestReadyFilesContainMasterManifest_IgnoresVariantsAndIncompleteFiles(t *testing.T) {
	t.Parallel()

	files := []*models.VideoFile{
		{
			FileType:         models.FileTypeHLS,
			S3Key:            "videos/u/v/hls/720p.m3u8",
			ProcessingStatus: models.ProcessingStatusCompleted,
		},
		{
			FileType:         models.FileTypeHLS,
			S3Key:            "videos/u/v/hls/master.m3u8",
			ProcessingStatus: models.ProcessingStatusProcessing,
		},
	}

	if readyFilesContainMasterManifest(files) {
		t.Fatal("expected incomplete or variant playlists to be ignored")
	}
}

func TestReadyFilesContainMasterManifest_IgnoresAudioOnly(t *testing.T) {
	t.Parallel()

	files := []*models.VideoFile{
		{
			FileType:         models.FileTypeAudio,
			S3Key:            "videos/u/v/audio/speech.flac",
			ProcessingStatus: models.ProcessingStatusCompleted,
		},
	}

	if readyFilesContainMasterManifest(files) {
		t.Fatal("expected audio-only files to be insufficient for playback readiness")
	}
}

func TestAddVideoInputsContainMasterManifest(t *testing.T) {
	t.Parallel()

	files := []AddVideoFileInput{
		{FileType: models.FileTypeHLS, S3Key: "videos/u/v/hls/main.m3u8"},
		{FileType: models.FileTypeThumbnail, S3Key: "videos/u/v/thumb.jpg"},
	}

	if !addVideoInputsContainMasterManifest(files) {
		t.Fatal("expected add inputs to require a master manifest")
	}
}

func TestAddVideoInputsContainMasterManifest_IgnoresAudioOnly(t *testing.T) {
	t.Parallel()

	files := []AddVideoFileInput{
		{FileType: models.FileTypeAudio, S3Key: "videos/u/v/audio/speech.flac"},
	}

	if addVideoInputsContainMasterManifest(files) {
		t.Fatal("expected audio-only add inputs to be insufficient for playback readiness")
	}
}

func TestFindSubtitleAudioInput(t *testing.T) {
	t.Parallel()

	files := []AddVideoFileInput{
		{FileType: models.FileTypeHLS, S3Key: "videos/u/v/hls/master.m3u8"},
		{FileType: models.FileTypeAudio, S3Bucket: "media", S3Key: "videos/u/v/audio/speech.flac"},
	}

	file, ok := findSubtitleAudioInput(files, "u", "v")
	if !ok {
		t.Fatal("expected subtitle audio to be detected")
	}
	if file.S3Bucket != "media" || file.S3Key != "videos/u/v/audio/speech.flac" {
		t.Fatalf("unexpected subtitle audio file: %#v", file)
	}
}

func TestFindSubtitleAudioInput_IgnoresInvalidAudio(t *testing.T) {
	t.Parallel()

	files := []AddVideoFileInput{
		{FileType: models.FileTypeAudio, S3Bucket: "media", S3Key: "videos/u/v/source.mp4"},
		{FileType: models.FileTypeAudio, S3Bucket: "media", S3Key: "videos/u/v/audio/preview.flac"},
		{FileType: models.FileTypeAudio, S3Bucket: "media", S3Key: "videos/other/v/audio/speech.flac"},
		{FileType: models.FileTypeAudio, S3Bucket: "", S3Key: "videos/u/v/audio/speech.flac"},
	}

	if _, ok := findSubtitleAudioInput(files, "u", "v"); ok {
		t.Fatal("expected invalid audio keys to be ignored")
	}
}
