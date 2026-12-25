package target

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// ErrNoSuchPlace: the folder or file is not there, or the request may not use it. Callers answer both the same way.
var ErrNoSuchPlace = errors.New("no such folder or file")

// AllowedFolders are the folders a request may use, with everything in them. The zero value allows none.
type AllowedFolders struct {
	Folders []string
	// Anywhere: every folder of the computer.
	Anywhere bool
	// Without: folders of this name are left out, wherever they are.
	Without string
}

// Place is a folder or file on a computer by its real path, without links.
type Place struct {
	Path          string
	home, without string
}

// Shows reports whether p, relative to the place or absolute, may be shown to anybody at all.
func (f Place) Shows(p string) bool {
	if !strings.HasPrefix(p, "/") {
		p = f.Path + "/" + p
	}
	return !privatePlace(p, f.home) && (f.without == "" || !slices.Contains(strings.Split(p, "/"), f.without))
}

// FindFolder looks up a folder on the computer. It has to be in one of the allowed folders after all links are resolved.
func FindFolder(ctx context.Context, exec ExecFunc, folder string, allowed AllowedFolders) (Place, error) {
	found, err := findPlaces(ctx, exec, folder, nil, allowed)
	if err != nil {
		return Place{}, err
	}
	return found[0], nil
}

// FindFile looks up a file in a folder that FindFolder would find. After all links are resolved it still has to be in there.
func FindFile(ctx context.Context, exec ExecFunc, folder, rel string, allowed AllowedFolders) (Place, error) {
	found, err := findPlaces(ctx, exec, folder, []string{ShellPathExpr(folder) + "/" + ShellQuote(rel)}, allowed)
	if err != nil {
		return Place{}, err
	}
	if !insideFolder(found[1].Path, found[0].Path) {
		return Place{}, ErrNoSuchPlace
	}
	return found[1], nil
}

// FindFirstFile returns the folder and the first of the named files in it that FindFile would find, "" when there is none.
func FindFirstFile(ctx context.Context, exec ExecFunc, folder string, names []string) (Place, string, Place, error) {
	if folder == "" || ValidateTargetPath(folder) != nil {
		return Place{}, "", Place{}, ErrNoSuchPlace
	}
	words := []string{ShellPathExpr(folder)}
	for _, n := range names {
		words = append(words, ShellPathExpr(folder)+"/"+ShellQuote(n))
	}
	real, home, err := realPaths(ctx, exec, words)
	if err != nil {
		return Place{}, "", Place{}, err
	}
	in := Place{Path: real[0], home: home}
	if privatePlace(in.Path, home) {
		return Place{}, "", Place{}, ErrNoSuchPlace
	}
	for i, n := range names {
		if p := real[i+1]; p != "" && insideFolder(p, in.Path) && in.Shows(p) {
			return in, n, Place{Path: p, home: home}, nil
		}
	}
	return in, "", Place{}, nil
}

// FindAnyFile looks up a file by a shell word, anywhere but in the places that nobody reads.
func FindAnyFile(ctx context.Context, exec ExecFunc, word string) (Place, error) {
	real, home, err := realPaths(ctx, exec, []string{word})
	if err != nil {
		return Place{}, err
	}
	if privatePlace(real[0], home) {
		return Place{}, ErrNoSuchPlace
	}
	return Place{Path: real[0], home: home}, nil
}

// OpenFileShellFn is open_file: it opens the real path $1 as 3 and once more as 4, and fails when the path leads somewhere
// else by now (TON-509). It enters the folder first, so nothing above the file can change any more, and what it opened has to
// be the file that lies there. Call it in a subshell: it changes the folder, and an error can end the shell.
const OpenFileShellFn = `file_id() { stat -c %d:%i "$1" 2>/dev/null || stat -f %d:%i "$1" 2>/dev/null; }
opened_id() {
  if [ -d /proc/self/fd ]; then stat -L -c %d:%i "/proc/self/fd/$1" 2>/dev/null
  elif [ "$1" = 3 ]; then { stat -L -c %d:%i - || stat -f %d:%i; } <&3 2>/dev/null
  else { stat -L -c %d:%i - || stat -f %d:%i; } <&4 2>/dev/null; fi
}
open_file() {
  dir=${1%/*}; dir=${dir:-/}; name=./${1##*/}
  cd -P -- "$dir" 2>/dev/null && [ "$(pwd -P)" = "$dir" ] && [ -f "$name" ] || return 1
  exec 3< "$name" 4< "$name" || return 1
  id=$(file_id "$name")
  [ ! -L "$name" ] && [ -n "$id" ] && [ "$id" = "$(opened_id 3)" ] && [ "$id" = "$(opened_id 4)" ]
}
`

// findPlaces returns the folder and then the files, given as shell words.
func findPlaces(ctx context.Context, exec ExecFunc, folder string, files []string, allowed AllowedFolders) ([]Place, error) {
	if folder == "" || ValidateTargetPath(folder) != nil {
		return nil, ErrNoSuchPlace
	}
	words := append([]string{ShellPathExpr(folder)}, files...)
	asked := len(words)
	if !allowed.Anywhere {
		for _, f := range allowed.Folders {
			if word := ShellPathExpr(f); f != "" && ValidateTargetPath(f) == nil && !slices.Contains(words[asked:], word) {
				words = append(words, word)
			}
		}
	}
	real, home, err := realPaths(ctx, exec, words)
	if err != nil {
		return nil, err
	}
	in := func(f string) bool { return f != "" && insideFolder(real[0], f) }
	if !allowed.Anywhere && !slices.ContainsFunc(real[asked:], in) {
		return nil, ErrNoSuchPlace
	}
	out := make([]Place, asked)
	for i, p := range real[:asked] {
		out[i] = Place{Path: p, home: home, without: allowed.Without}
		if p == "" || !out[i].Shows(p) {
			return nil, ErrNoSuchPlace
		}
	}
	return out, nil
}

const (
	placesBegin = "__TON_PLACES__"
	placesEnd   = "__TON_PLACES_END__"
	// realPathShellFn prints the path of a folder or file without any link, or an empty line. "cd -P" goes the way the
	// system does: "link/.." is the folder above the one that the link names. The shell drops line breaks at the end of an
	// answer, so each one ends with a dot, and a path with a line break in it is left out.
	realPathShellFn = `nl='
'
cr=$(printf '\r')
real_path() {
  p=$1; n=0; d=; f=
  while [ -L "$p" ] && [ ! -d "$p" ]; do
    n=$((n + 1)); [ "$n" -gt 40 ] && break
    l=$(readlink -n "$p" && echo .) || break
    l=${l%.}
    case "$l" in /*) p=$l ;; *) p=${p%/*}/$l ;; esac
  done
  if [ -d "$p" ]; then d=$p
  elif [ -f "$p" ] && [ ! -L "$p" ]; then d=${p%/*}/; f=/${p##*/}
  fi
  [ -n "$d" ] && r=$(cd -P -- "$d" 2>/dev/null && pwd -P && echo .) || r=
  r=${r%"$nl."}
  [ -n "$r" ] && [ -n "$f" ] && r=${r%/}$f
  case "$r" in *"$nl"*|*"$cr"*) r= ;; esac
  printf '%s\n' "$r"
}
`
)

// realPaths resolves shell words to paths without links, "" for what is not there, and the home folder.
func realPaths(ctx context.Context, exec ExecFunc, words []string) ([]string, string, error) {
	const limit = 8 * time.Second
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err := exec(ctx, ExecRequest{Command: realPathsScript(words), Shell: true, Timeout: limit})
	if err != nil {
		return nil, "", fmt.Errorf("look up a folder: %w", err)
	}
	if res == nil {
		return nil, "", errors.New("look up a folder: no answer")
	}
	return parseRealPaths(res.Stdout, len(words))
}

func realPathsScript(words []string) string {
	script := realPathShellFn + "echo " + placesBegin + "\nreal_path \"${HOME:-/nonexistent}\"\n"
	for _, w := range words {
		script += "real_path " + w + "\n"
	}
	return script + "echo " + placesEnd + "\n"
}

// parseRealPaths reads the answer of realPathsScript for n words.
func parseRealPaths(stdout string, n int) ([]string, string, error) {
	lines := strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	begin := slices.Index(lines, placesBegin)
	end := begin + n + 2
	if begin < 0 || end >= len(lines) || lines[end] != placesEnd {
		return nil, "", ErrNoSuchPlace
	}
	real := lines[begin+2 : end]
	for i, p := range real {
		// A space at the end would be cut off on the way to a command, and the path name another place.
		if p != "" && (path.Clean(p) != p || !strings.HasPrefix(p, "/") || strings.TrimSpace(p) != p) {
			real[i] = ""
		}
	}
	return real, lines[begin+1], nil
}
