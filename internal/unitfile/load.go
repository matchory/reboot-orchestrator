package unitfile

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// fsPath maps an absolute directory to the unrooted form fs.FS expects.
func fsPath(elem ...string) string {
	return strings.TrimPrefix(path.Join(elem...), "/")
}

type dropin struct{ name, display, fsName string }

// dropins lists *.conf files across dirs; a name in an earlier dir hides the
// same name in later ones. The result is sorted by file name.
func dropins(dirs []string, sub string, fsys fs.FS) ([]dropin, error) {
	seen := map[string]bool{}
	var out []dropin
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
			if e.IsDir() || !strings.HasSuffix(n, ".conf") || seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, dropin{n, path.Join(dir, n), fsPath(dir, n)})
		}
	}
	slices.SortFunc(out, func(a, b dropin) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

func (f *File) add(display, fsName string, fsys fs.FS) error {
	data, err := fs.ReadFile(fsys, fsName)
	if err != nil {
		return err
	}
	as, err := Parse(strings.NewReader(string(data)), display)
	if err != nil {
		return err
	}
	f.Sources = append(f.Sources, display)
	f.Assignments = append(f.Assignments, as...)
	return nil
}

func (f *File) addDropins(ds []dropin, fsys fs.FS) error {
	for _, d := range ds {
		if err := f.add(d.display, d.fsName, fsys); err != nil {
			return err
		}
	}
	return nil
}

func isMask(fsName string, fsys fs.FS) (bool, error) {
	info, err := fs.Lstat(fsys, fsName)
	if err != nil {
		return false, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := fs.ReadLink(fsys, fsName)
		if err != nil {
			return false, err
		}
		if target == "/dev/null" {
			return true, nil
		}
	}
	data, err := fs.ReadFile(fsys, fsName)
	if err != nil {
		return false, err
	}
	return len(data) == 0, nil
}

func Load(name string, dirs []string, fsys fs.FS) (*File, error) {
	f := &File{Name: name}
	found := false
	for _, d := range dirs {
		fsName := fsPath(d, name)
		if _, err := fs.Lstat(fsys, fsName); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		found = true
		masked, err := isMask(fsName, fsys)
		if err != nil {
			return nil, err
		}
		display := path.Join(d, name)
		if masked {
			f.Masked = true
			f.Sources = []string{display}
			return f, nil
		}
		if err := f.add(display, fsName, fsys); err != nil {
			return nil, err
		}
		break
	}
	ds, err := dropins(dirs, name+".d", fsys)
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
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		ents, err := fs.ReadDir(fsys, fsPath(d))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			n := e.Name()
			if e.IsDir() || !strings.HasSuffix(n, suffix) || seen[n] {
				continue
			}
			seen[n] = true
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

func LoadDropins(baseFile string, dropinDirs []string, fsys fs.FS) (*File, error) {
	f := &File{Name: path.Base(baseFile)}
	err := f.add(baseFile, fsPath(baseFile), fsys)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	ds, err := dropins(dropinDirs, ".", fsys)
	if err != nil {
		return nil, err
	}
	if err := f.addDropins(ds, fsys); err != nil {
		return nil, err
	}
	return f, nil
}
