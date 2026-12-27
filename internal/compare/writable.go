package compare

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"

	"github.com/phuoctmse/larxus/internal/engine"
)

const (
	rootUID          = "0"
	writableByOthers = 0o022
	permissionBits   = 0o7777
)

type writer struct {
	uids              []string
	atReady, own, old map[string]engine.File
	changedFolders    map[string]bool
}

func (f Facts) runsWithoutRoot() bool {
	return len(f.UIDs) > 0 && !slices.Contains(f.UIDs, rootUID)
}

func unwritable(newFacts Facts, oldData map[string]engine.File) []string {
	if newFacts.FilesError != "" || !newFacts.runsWithoutRoot() {
		return nil
	}

	writes := writer{newFacts.UIDs, newFacts.FilesAtReady, newFacts.Files, oldData, map[string]bool{}}
	writes.findChangedFolders()

	places := map[string]bool{}

	for name, file := range writes.own {
		if file.Folder || !writes.owns(file) || !writes.changed(name) {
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

func (w writer) changed(name string) bool {
	before, existed := w.atReady[name]
	now, exists := w.own[name]

	return existed != exists || before.Bytes != now.Bytes || !before.Modified.Equal(now.Modified)
}

func (w writer) findChangedFolders() {
	for _, files := range []map[string]engine.File{w.atReady, w.own} {
		for name, file := range files {
			_, existed := w.atReady[name]
			_, exists := w.own[name]

			if existed != exists {
				w.changedFolders[path.Dir(name)] = true
			}

			if file.Folder && w.changed(name) {
				w.changedFolders[name] = true
			}
		}
	}
}

func (w writer) mayReplace(name string) bool {
	folder := path.Dir(name)

	return w.changedFolders[folder] || !w.own[folder].Modified.Before(w.own[name].Modified)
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

		if !w.mayReplace(name) {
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
