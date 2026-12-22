package oldagent

import (
	"bytes"
	"encoding/binary"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const zombie = 5 // SZOMB in sys/proc.h

func processes() ([]process, error) {
	list, err := unix.SysctlKinfoProcSlice("kern.proc.uid", os.Geteuid())
	if err != nil {
		return nil, err
	}
	out := make([]process, 0, len(list))
	for i := range list {
		if list[i].Proc.P_stat != zombie {
			out = append(out, read(&list[i]))
		}
	}
	return out, nil
}

func lookup(pid int) (process, bool) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(info.Proc.P_pid) != pid || info.Proc.P_stat == zombie {
		return process{}, false
	}
	return read(info), true
}

func read(info *unix.KinfoProc) process {
	p := process{pid: int(info.Proc.P_pid), parent: int(info.Eproc.Ppid), group: int(info.Eproc.Pgid)}
	start := info.Proc.P_starttime
	p.started = time.Unix(start.Sec, int64(start.Usec)*1000)
	p.session, _ = unix.Getsid(p.pid)
	if raw, err := unix.SysctlRaw("kern.procargs2", p.pid); err == nil {
		p.args, p.env = splitArguments(raw)
	}
	return p
}

// splitArguments reads kern.procargs2: the number of arguments, the program's path, the arguments and
// the environment. macOS leaves the environment out for its own programs; env is nil then.
func splitArguments(raw []byte) (args, env []string) {
	if len(raw) < 4 {
		return nil, nil
	}
	count := int(binary.LittleEndian.Uint32(raw))
	_, rest, ok := bytes.Cut(raw[4:], []byte{0})
	if !ok {
		return nil, nil
	}
	for i, field := range bytes.Split(bytes.TrimLeft(rest, "\x00"), []byte{0}) {
		switch {
		case i < count:
			args = append(args, string(field))
		case bytes.IndexByte(field, '=') > 0:
			env = append(env, string(field))
		}
	}
	return args, env
}
