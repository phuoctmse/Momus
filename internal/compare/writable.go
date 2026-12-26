package compare

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"time"

	"github.com/phuoctmse/momus/internal/engine"
)

const (
	rootUID          = "0"
	writableByOthers = 0o022
	permissionBits   = 0o7777
)

type writer struct {
	uids     []string
	readyAt  time.Time
	own, old map[string]engine.File
}

func unwritable(newFacts Facts, oldData map[string]engine.File) []string {
	if len(newFacts.UIDs) == 0 || slices.Contains(newFacts.UIDs, rootUID) {
		return nil
	}

	writes := writer{newFacts.UIDs, newFacts.ReadyAt.Truncate(time.Second), newFacts.Files, oldData}
	places := map[string]bool{}

	for name, file := range writes.own {
		if file.Folder || !writes.owns(file) || !writes.changed(file) {
			continue
		}

		if place := writes.obstacle(name); place != "" {
			places[place] = true
		}
	}

	var described []string

	for _, place := range slices.Sorted(maps.Keys(places)) {
		file := oldData[place]
		described = append(described, fmt.Sprintf("%s (uid %d, mode %04o)", place, file.UID, file.Mode&permissionBits))
	}

	return shorten(described)
}

func (w writer) owns(file engine.File) bool {
	return slices.Contains(w.uids, strconv.Itoa(file.UID))
}

func (w writer) changed(file engine.File) bool {
	return !file.Modified.Before(w.readyAt)
}

func (w writer) blocked(file engine.File) bool {
	return !w.owns(file) && file.Mode&writableByOthers == 0
}

func (w writer) obstacle(name string) string {
	folder := path.Dir(name)

	if file, exists := w.old[name]; exists {
		if !w.blocked(file) {
			return ""
		}

		if !w.changed(w.own[folder]) {
			return name
		}
	}

	for folder != "/" {
		if file, exists := w.old[folder]; exists {
			if w.blocked(file) {
				return folder
			}

			return ""
		}

		folder = path.Dir(folder)
	}

	return ""
}
