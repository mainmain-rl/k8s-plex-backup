package targz

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
)

// TempSuffix is appended to the archive name while it is being written. The
// file is renamed to its final name only once it is complete, so a failed or
// interrupted backup never leaves a truncated file that looks like a valid
// backup.
const TempSuffix = ".tmp"

// TarGzDirectory creates an archive .tar.gz (destFile) of the directory
// srcDir. It will include all files and subdirectories, preserving the
// directory structure, except any entry listed in excludeNames: each name
// is matched against the base name of every file or directory encountered
// (e.g. "Cache" matches ".../Plex Media Server/Cache" no matter how deep
// it is). A matching directory is skipped along with everything
// underneath it, mirroring `tar --exclude=NAME`. A matching file is
// skipped on its own.
//
// Files, symlinks or directories that can't be read due to a permission
// error are logged and skipped rather than aborting the whole archive
// (e.g. Plex's .LocalAdminToken, only readable by its owning process) —
// their paths are returned in skippedPaths so the caller can decide
// whether that's acceptable.
//
// The walk stops with an error as soon as ctx is cancelled.
//
// The archive is first written to destFile + TempSuffix, synced to disk,
// then atomically renamed to destFile. On error the temporary file is
// removed and destFile is never created. Excluded entries are logged too but are not
// added to skippedPaths, since they were left out on purpose rather than
// because of an error.
func TarGzDirectory(ctx context.Context, srcDir, destFile string, excludeNames ...string) (skippedPaths []string, err error) {
	tmpFile := destFile + TempSuffix
	skippedPaths, err = writeTarGz(ctx, srcDir, tmpFile, excludeNames...)
	if err != nil {
		if rmErr := os.Remove(tmpFile); rmErr != nil && !os.IsNotExist(rmErr) {
			log.Printf("could not remove incomplete archive %s: %v", tmpFile, rmErr)
		}
		return skippedPaths, err
	}
	if err := os.Rename(tmpFile, destFile); err != nil {
		_ = os.Remove(tmpFile)
		return skippedPaths, fmt.Errorf("error renaming %s to %s: %w", tmpFile, destFile, err)
	}
	return skippedPaths, nil
}

// writeTarGz writes the archive to destFile and flushes it to disk. All
// writers are closed (and their errors reported) before it returns.
func writeTarGz(ctx context.Context, srcDir, destFile string, excludeNames ...string) (skippedPaths []string, err error) {
	out, err := os.Create(destFile)
	if err != nil {
		return nil, fmt.Errorf("error creating file %s: %w", destFile, err)
	}
	// Deferred calls run in reverse order: tar, then gzip are closed (and
	// flushed) before the file is synced and closed.
	defer func() {
		if err == nil {
			if serr := out.Sync(); serr != nil {
				err = fmt.Errorf("error syncing file %s: %w", destFile, serr)
			}
		}
		if cerr := out.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("error closing file %s: %w", destFile, cerr)
		}
	}()

	gzWriter := gzip.NewWriter(out)
	defer func() {
		if cerr := gzWriter.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("error closing gzip writer: %w", cerr)
		}
	}()

	tarWriter := tar.NewWriter(gzWriter)
	defer func() {
		if cerr := tarWriter.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("error closing tar writer: %w", cerr)
		}
	}()

	srcDir = filepath.Clean(srcDir)

	exclude := make(map[string]struct{}, len(excludeNames))
	for _, name := range excludeNames {
		exclude[name] = struct{}{}
	}

	err = filepath.Walk(srcDir, func(path string, info os.FileInfo, walkErr error) error {
		// Stop as soon as the job is asked to shut down (SIGTERM), so that
		// the StatefulSet can be scaled back up within the grace period.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("archive aborted: %w", ctxErr)
		}
		if walkErr != nil {
			if os.IsPermission(walkErr) {
				log.Printf("skipping %s: permission denied", path)
				skippedPaths = append(skippedPaths, path)
				return nil
			}
			return walkErr
		}

		// Never exclude the root itself, only entries underneath it.
		if path != srcDir {
			if _, excluded := exclude[info.Name()]; excluded {
				if info.IsDir() {
					log.Printf("skipping excluded directory %s", path)
					return filepath.SkipDir
				}
				log.Printf("skipping excluded file %s", path)
				return nil
			}
		}

		relPath, relErr := filepath.Rel(filepath.Dir(srcDir), path)
		if relErr != nil {
			return relErr
		}

		var link string
		isSymlink := info.Mode()&os.ModeSymlink != 0
		if isSymlink {
			link, relErr = os.Readlink(path)
			if relErr != nil {
				if os.IsPermission(relErr) {
					log.Printf("skipping %s: permission denied", path)
					skippedPaths = append(skippedPaths, path)
					return nil
				}
				return fmt.Errorf("error reading symlink %s: %w", path, relErr)
			}
		}

		var f *os.File
		if !info.IsDir() && !isSymlink {
			var oErr error
			f, oErr = os.Open(path)
			if oErr != nil {
				if os.IsPermission(oErr) {
					log.Printf("skipping %s: permission denied", path)
					skippedPaths = append(skippedPaths, path)
					return nil
				}
				return fmt.Errorf("error opening %s: %w", path, oErr)
			}
			defer f.Close() //nolint:errcheck
		}

		header, hErr := tar.FileInfoHeader(info, link)
		if hErr != nil {
			return fmt.Errorf("error creating tar header for %s: %w", path, hErr)
		}
		header.Name = filepath.ToSlash(relPath)

		if wErr := tarWriter.WriteHeader(header); wErr != nil {
			return fmt.Errorf("error writing header for %s: %w", path, wErr)
		}

		// Nothing to copy for a directory or a symbolic link.
		if info.IsDir() || isSymlink {
			return nil
		}

		if _, cErr := io.Copy(tarWriter, f); cErr != nil {
			return fmt.Errorf("error copying content of %s: %w", path, cErr)
		}

		return nil
	})

	return skippedPaths, err
}
