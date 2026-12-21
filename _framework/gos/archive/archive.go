// Package archive packs and unpacks tar and zip files.
package archive

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gos-build/gos/stop"
)

// Archive packs and unpacks files. It stops the script on a failure.
//
// What is unpacked stays in its folder: an archive with an absolute path, with
// a .. or with a link that leads out of the folder stops the script. Unpacked
// files are never writable for others, and keep their time.
type Archive interface {
	// TarGz packs files into a .tar.gz: {"bin/tool": path} has the file or
	// folder at path under the name bin/tool.
	TarGz(out string, files map[string]any)
	// Untar unpacks a .tar, .tar.gz or .tar.bz2 into a folder, which is created
	// if needed.
	Untar(in string, folder string)
	// Zip packs files into a .zip, like TarGz.
	Zip(out string, files map[string]any)
	// Unzip unpacks a .zip into a folder, which is created if needed.
	Unzip(in string, folder string)
}

type archive struct{}

func NewArchive() Archive {
	return archive{}
}

func (archive) TarGz(out string, files map[string]any) {
	stop.IfErr(create(out, files, func(target io.Writer, entries []entry) error {
		compressed := gzip.NewWriter(target)
		packed := tar.NewWriter(compressed)
		for _, entry := range entries {
			header, err := tar.FileInfoHeader(entry.info, entry.link)
			if err != nil {
				return err
			}
			header.Name = entry.name
			// who owns the files here means nothing elsewhere
			header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
			header.AccessTime, header.ChangeTime = time.Time{}, time.Time{}
			if err := packed.WriteHeader(header); err != nil {
				return err
			}
			if err := entry.writeTo(packed); err != nil {
				return err
			}
		}
		return errors.Join(packed.Close(), compressed.Close())
	}))
}

func (archive) Zip(out string, files map[string]any) {
	stop.IfErr(create(out, files, func(target io.Writer, entries []entry) error {
		packed := zip.NewWriter(target)
		for _, entry := range entries {
			header, err := zip.FileInfoHeader(entry.info)
			if err != nil {
				return err
			}
			header.Name = entry.name
			if !entry.info.IsDir() {
				header.Method = zip.Deflate
			}
			writer, err := packed.CreateHeader(header)
			if err != nil {
				return err
			}
			if entry.link != "" {
				_, err = io.WriteString(writer, entry.link)
			} else {
				err = entry.writeTo(writer)
			}
			if err != nil {
				return err
			}
		}
		return packed.Close()
	}))
}

// entry is a file, folder or link to pack.
type entry struct {
	name string // with / between folders, and at the end of a folder
	path string
	link string // where a link leads
	info fs.FileInfo
}

func (thisRef entry) writeTo(target io.Writer) error {
	if !thisRef.info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(thisRef.path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(target, file)
	return err
}

// create writes an archive next to its final place first: a failure leaves no
// half archive.
func create(out string, files map[string]any, write func(io.Writer, []entry) error) error {
	entries, err := findEntries(files)
	if err != nil {
		return err
	}
	target, err := os.CreateTemp(filepath.Dir(out), ".gos-archive-")
	if err != nil {
		return err
	}
	defer os.Remove(target.Name())
	buffered := bufio.NewWriter(target)
	if err := errors.Join(write(buffered, entries), buffered.Flush(), target.Close()); err != nil {
		return fmt.Errorf("%s: %w", out, err)
	}
	if err := os.Chmod(target.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(target.Name(), out)
}

// findEntries lists what to pack, sorted by name.
func findEntries(files map[string]any) ([]entry, error) {
	var entries []entry
	for _, name := range slices.Sorted(maps.Keys(files)) {
		root, ok := files[name].(string)
		if !ok {
			return nil, fmt.Errorf("the archive's %q needs the path of a file, not %v", name, files[name])
		}
		clean := path.Clean(filepath.ToSlash(name))
		if !filepath.IsLocal(filepath.FromSlash(clean)) {
			return nil, fmt.Errorf("%q can't be a name in an archive", name)
		}
		// a link that is asked for by its name is followed
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			return nil, err
		}
		err = filepath.WalkDir(root, func(at string, found fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(root, at)
			if err != nil {
				return err
			}
			info, err := found.Info()
			if err != nil {
				return err
			}
			item := entry{name: path.Join(clean, filepath.ToSlash(relative)), path: at, info: info}
			switch {
			case info.IsDir():
				if item.name == "." {
					return nil
				}
				item.name += "/"
			case info.Mode()&fs.ModeSymlink != 0:
				if item.link, err = os.Readlink(at); err != nil {
					return err
				}
				item.link = filepath.ToSlash(item.link)
			case !info.Mode().IsRegular():
				return fmt.Errorf("can't pack %s: it is not a file, folder or link", at)
			}
			entries = append(entries, item)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (archive) Untar(in string, folder string) {
	stop.IfErr(untar(in, folder))
}

func untar(in, folder string) error {
	file, err := os.Open(in)
	if err != nil {
		return err
	}
	defer file.Close()

	buffered := bufio.NewReader(file)
	var source io.Reader = buffered
	start, _ := buffered.Peek(6)
	switch {
	case strings.HasPrefix(string(start), "\x1f\x8b"):
		if source, err = gzip.NewReader(buffered); err != nil {
			return fmt.Errorf("%s: %w", in, err)
		}
	case strings.HasPrefix(string(start), "BZh"):
		source = bzip2.NewReader(buffered)
	case strings.HasPrefix(string(start), "\xfd7zXZ"), strings.HasPrefix(string(start), "\x28\xb5\x2f\xfd"):
		return fmt.Errorf("%s: Go can't read xz and zstd: unpack it with the tar command", in)
	}

	return unpack(in, folder, func(to *target) error {
		packed := tar.NewReader(source)
		for {
			header, err := packed.Next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			switch header.Typeflag {
			case tar.TypeXGlobalHeader: // git archive's comment
			case tar.TypeDir:
				err = to.addFolder(header.Name)
			case tar.TypeReg:
				err = to.addFile(header.Name, header.FileInfo(), packed)
			case tar.TypeLink:
				err = to.addCopy(header.Name, header.Linkname)
			case tar.TypeSymlink:
				err = to.addLink(header.Name, header.Linkname)
			default:
				err = fmt.Errorf("%s is not a file, folder or link", header.Name)
			}
			if err != nil {
				return err
			}
		}
	})
}

func (archive) Unzip(in string, folder string) {
	stop.IfErr(unzip(in, folder))
}

func unzip(in, folder string) error {
	packed, err := zip.OpenReader(in)
	if err != nil {
		return fmt.Errorf("%s: %w", in, err)
	}
	defer packed.Close()

	return unpack(in, folder, func(to *target) error {
		for _, file := range packed.File {
			if err := unzipOne(to, file); err != nil {
				return err
			}
		}
		return nil
	})
}

func unzipOne(to *target, file *zip.File) error {
	mode := file.Mode()
	if mode.IsDir() {
		return to.addFolder(file.Name)
	}
	source, err := file.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	switch {
	case mode&fs.ModeSymlink != 0:
		link, err := io.ReadAll(io.LimitReader(source, 1<<16))
		if err != nil {
			return err
		}
		return to.addLink(file.Name, string(link))
	case mode.IsRegular():
		return to.addFile(file.Name, file.FileInfo(), source)
	}
	return fmt.Errorf("%s is not a file, folder or link", file.Name)
}
