package unitfile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/matchory/reboot-orchestrator/internal/paths"
)

// fsPath maps an absolute directory to the unrooted form fs.FS expects.
func fsPath(elem ...string) string {
	return paths.Rel(path.Join(elem...))
}

type entry struct{ name, dir string }

// readDirs lists the non-directory entries of sub in every dir that pass
// keep; a name in an earlier dir hides the same name in later ones. The result
// is sorted by name.
func readDirs(dirs []string, sub string, keep func(name string) bool, fsys fs.FS) ([]entry, error) {
	seen := map[string]bool{}
	var out []entry
	for _, d := range dirs {
		dir := path.Join(d, sub)
		ents, err := fs.ReadDir(fsys, fsPath(dir))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			n := e.Name()
			if e.IsDir() || !keep(n) || seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, entry{n, dir})
		}
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

// read returns the contents of a unit file and whether it masks the unit
// (symlink to /dev/null, or empty). An absent file yields an error satisfying
// fs.ErrNotExist; any later failure, e.g. a dangling symlink, does not, so it
// is never mistaken for absence.
func read(display string, fsys fs.FS) (data []byte, masked bool, err error) {
	name := fsPath(display)
	info, err := fs.Lstat(fsys, name)
	if err != nil {
		return nil, false, err
	}
	fail := func(err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s: unreadable (dangling symlink?): %v", display, err)
		}
		return fmt.Errorf("%s: %w", display, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := fs.ReadLink(fsys, name)
		if err != nil {
			return nil, false, fail(err)
		}
		if target == "/dev/null" {
			return nil, true, nil
		}
	}
	data, err = fs.ReadFile(fsys, name)
	if err != nil {
		return nil, false, fail(err)
	}
	return data, len(data) == 0, nil
}

func (f *File) add(display string, data []byte) error {
	as, err := Parse(bytes.NewReader(data), display)
	if err != nil {
		return err
	}
	f.Sources = append(f.Sources, display)
	f.Assignments = append(f.Assignments, as...)
	return nil
}

func (f *File) addDropins(ds []entry, fsys fs.FS) error {
	for _, d := range ds {
		display := path.Join(d.dir, d.name)
		data, masked, err := read(display, fsys)
		if err != nil {
			return err
		}
		if masked {
			continue
		}
		if err := f.add(display, data); err != nil {
			return err
		}
	}
	return nil
}

func isConf(n string) bool { return strings.HasSuffix(n, ".conf") }

func Load(name string, dirs []string, fsys fs.FS) (*File, error) {
	f := &File{Name: name}
	found := false
	for _, d := range dirs {
		display := path.Join(d, name)
		data, masked, err := read(display, fsys)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		found = true
		if masked {
			f.Masked = true
			f.Sources = []string{display}
			return f, nil
		}
		if err := f.add(display, data); err != nil {
			return nil, err
		}
		break
	}
	ds, err := readDirs(dirs, name+".d", isConf, fsys)
	if err != nil {
		return nil, err
	}
	if !found && len(ds) == 0 {
		return nil, fmt.Errorf("%s: %w", name, fs.ErrNotExist)
	}
	if err := f.addDropins(ds, fsys); err != nil {
		return nil, err
	}
	return f, nil
}

func List(dirs []string, suffix string, fsys fs.FS) ([]string, error) {
	ents, err := readDirs(dirs, ".", func(n string) bool { return strings.HasSuffix(n, suffix) }, fsys)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ents))
	for i, e := range ents {
		out[i] = e.name
	}
	return out, nil
}

func LoadDropins(baseFile string, dropinDirs []string, fsys fs.FS) (*File, error) {
	f := &File{Name: path.Base(baseFile)}
	data, _, err := read(baseFile, fsys)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := f.add(baseFile, data); err != nil {
			return nil, err
		}
	}
	ds, err := readDirs(dropinDirs, ".", isConf, fsys)
	if err != nil {
		return nil, err
	}
	if err := f.addDropins(ds, fsys); err != nil {
		return nil, err
	}
	return f, nil
}
