package compare

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/phuoctmse/momus/internal/engine"
)

const minEntriesToGroup = 3

type Tally struct {
	Files int
	Bytes int64
}

type Stray struct {
	Tally

	Path string
}

func (r *runner) findWrittenData(
	ctx context.Context, id string, mounts []engine.ContainerMount, facts *Facts,
) error {
	var err error

	if facts.Files, err = r.volumeFiles(ctx, id, mounts); err != nil {
		return err
	}

	for _, volume := range r.options.Volumes {
		facts.Volumes[volume] = tallyBelow(volume, facts.Files, mounts)
	}

	strays, err := r.tallyStrays(ctx, id, mounts)
	if err != nil {
		return err
	}

	facts.Strays = group(strays)
	slices.SortFunc(facts.Strays, func(a, b Stray) int { return cmp.Compare(b.Bytes, a.Bytes) })

	return nil
}

func (r *runner) volumeFiles(
	ctx context.Context, id string, mounts []engine.ContainerMount,
) (map[string]engine.File, error) {
	files := map[string]engine.File{}

	for _, volume := range r.options.Volumes {
		found, err := r.filesIn(ctx, id, volume+"/.", mounts)
		if err != nil {
			return nil, fmt.Errorf("reading volume %s: %w", volume, err)
		}

		maps.Copy(files, found)
	}

	return files, nil
}

func (r *runner) filesIn(
	ctx context.Context, id, source string, mounts []engine.ContainerMount,
) (map[string]engine.File, error) {
	files, err := r.docker.Files(ctx, id, source)

	return withoutMounts(files, source, mountsBelow(source, mounts)), err
}

func withoutMounts(files []engine.File, source string, mounts []engine.ContainerMount) map[string]engine.File {
	found := map[string]engine.File{}

	for _, file := range files {
		if name := path.Join(path.Dir(source), file.Name); !isMounted(name, mounts) {
			found[name] = file
		}
	}

	return found
}

func tallyBelow(place string, files map[string]engine.File, mounts []engine.ContainerMount) Tally {
	var tally Tally

	below := mountsBelow(place, mounts)

	for name, file := range files {
		if !file.Folder && isUnder(name, path.Clean(place)) && !isMounted(name, below) {
			tally.Files++
			tally.Bytes += file.Bytes
		}
	}

	return tally
}

func mountsBelow(place string, mounts []engine.ContainerMount) []engine.ContainerMount {
	var below []engine.ContainerMount

	place = path.Clean(place)

	for _, mount := range mounts {
		if mount.Destination != place && isUnder(mount.Destination, place) {
			below = append(below, mount)
		}
	}

	return below
}

func (r *runner) tallyStrays(ctx context.Context, id string, mounts []engine.ContainerMount) ([]Stray, error) {
	strays, err := r.appendStrays(ctx, id, nil, r.anonymousVolumes(mounts), mounts)
	if err != nil {
		return nil, err
	}

	changes, err := r.docker.Changes(ctx, id)
	if err != nil {
		return nil, err
	}

	outside := slices.DeleteFunc(written(changes), func(changed string) bool {
		return isExpectedScratch(changed) || isMounted(changed, mounts)
	})

	return r.appendStrays(ctx, id, strays, outside, mounts)
}

func (r *runner) anonymousVolumes(mounts []engine.ContainerMount) []string {
	var paths []string

	for _, mount := range mounts {
		if mount.Type == "volume" && !slices.Contains(r.options.Volumes, mount.Destination) {
			paths = append(paths, mount.Destination)
		}
	}

	return paths
}

func (r *runner) appendStrays(
	ctx context.Context, id string, strays []Stray, paths []string, mounts []engine.ContainerMount,
) ([]Stray, error) {
	for _, place := range paths {
		files, err := r.filesIn(ctx, id, place, mounts)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", place, err)
		}

		if tally := tallyBelow(place, files, mounts); tally.Files > 0 {
			strays = append(strays, Stray{Tally: tally, Path: place})
		}
	}

	return strays, nil
}

func isExpectedScratch(changed string) bool {
	return slices.ContainsFunc([]string{
		"/tmp", "/var/tmp", "/run", "/var/run", "/dev", "/proc", "/sys", "/var/cache", "/var/log",
		"/etc/hosts", "/etc/hostname", "/etc/resolv.conf", "/etc/mtab",
	}, func(folder string) bool { return isUnder(changed, folder) })
}

func isMounted(changed string, mounts []engine.ContainerMount) bool {
	return slices.ContainsFunc(mounts, func(mount engine.ContainerMount) bool {
		return isUnder(changed, mount.Destination)
	})
}

func isUnder(name, folder string) bool {
	return name == folder || strings.HasPrefix(name, strings.TrimSuffix(folder, "/")+"/")
}

func group(strays []Stray) []Stray {
	entries, total := map[string]int{}, map[string]Tally{}

	for _, stray := range strays {
		folder := path.Dir(stray.Path)
		sum := total[folder]
		entries[folder]++
		total[folder] = Tally{Files: sum.Files + stray.Files, Bytes: sum.Bytes + stray.Bytes}
	}

	var grouped []Stray

	reported := map[string]bool{}

	for _, stray := range strays {
		folder := path.Dir(stray.Path)
		if folder == "/" || entries[folder] < minEntriesToGroup {
			grouped = append(grouped, stray)
		} else if !reported[folder] {
			reported[folder] = true
			grouped = append(grouped, Stray{Tally: total[folder], Path: folder})
		}
	}

	return grouped
}

func written(changes []engine.Change) []string {
	slices.SortFunc(changes, func(a, b engine.Change) int { return strings.Compare(a.Path, b.Path) })

	added, hasChangedEntries := map[string]bool{}, map[string]bool{}

	for _, change := range changes {
		if change.Kind == engine.Added {
			added[change.Path] = true
		}

		hasChangedEntries[path.Dir(change.Path)] = true
	}

	var paths []string

	for _, change := range changes {
		topOfNewTree := change.Kind == engine.Added && !added[path.Dir(change.Path)]
		modifiedInPlace := change.Kind == engine.Modified && !hasChangedEntries[change.Path]

		if topOfNewTree || modifiedInPlace {
			paths = append(paths, change.Path)
		}
	}

	return paths
}
