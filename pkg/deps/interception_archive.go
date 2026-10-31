package deps

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/portwatcher/aliceloop/pkg/maaext"
)

const (
	interceptionReleaseURL = "https://github.com/oblitum/Interception/releases/tag/v1.0.1"
	installInputTimeout    = 10 * time.Minute
	inputInstallerEntry    = "Interception/command line installer/install-interception.exe"
)

type inputRelease struct{ url, archiveSHA, installerSHA string }

// Pinned from the official v1.0.1 release. No executable is bundled in
// AliceLoop, and neither recipes nor configuration can select another source.
var officialInterception = inputRelease{
	url:          "https://github.com/oblitum/Interception/releases/download/v1.0.1/Interception.zip",
	archiveSHA:   "ad038963d6413055765128b0b931f6e765147c9916dba79e65d872b261f9af10",
	installerSHA: "e137863a79da797f08e7a137280ff2a123809044a888fd75ce9c973198915abe",
}

func prepareInputInstaller(ctx context.Context, dir string, client maaext.Fetcher, release inputRelease, progress func(Progress)) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	archive := filepath.Join(dir, "Interception-v1.0.1.zip")
	if sum, err := maaext.FileSHA256(archive); err != nil || sum != release.archiveSHA {
		if err := maaext.Download(ctx, client, release.url, archive, 4<<20, "Interception v1.0.1", adapt(progress)); err != nil {
			return "", err
		}
	}
	if progress != nil {
		progress(Progress{Stage: "verify", Message: "校验 Interception 官方安装包"})
	}
	sum, err := maaext.FileSHA256(archive)
	if err != nil {
		return "", err
	}
	if sum != release.archiveSHA {
		os.Remove(archive)
		return "", fmt.Errorf("Interception archive checksum mismatch")
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return "", err
	}
	defer z.Close()
	var data []byte
	for _, entry := range z.File {
		if entry.Name != inputInstallerEntry {
			continue
		}
		if data != nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 > 2<<20 {
			return "", fmt.Errorf("invalid Interception installer entry")
		}
		r, err := entry.Open()
		if err != nil {
			return "", err
		}
		data, err = io.ReadAll(io.LimitReader(r, 2<<20+1))
		r.Close()
		if err != nil {
			return "", err
		}
	}
	if len(data) == 0 || len(data) > 2<<20 {
		return "", fmt.Errorf("Interception archive has no valid installer")
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != release.installerSHA {
		return "", fmt.Errorf("Interception installer checksum mismatch")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// A fresh path avoids overwriting an installer still running after the
	// caller canceled. Keep it while Windows may still be displaying UAC.
	file, err := os.CreateTemp(dir, "install-interception-*.exe")
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil {
		os.Remove(file.Name())
		return "", err
	}
	if closeErr != nil {
		os.Remove(file.Name())
		return "", closeErr
	}
	return file.Name(), nil
}
