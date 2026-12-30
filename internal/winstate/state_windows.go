// Package winstate implements private, serialized file replacement for the
// Windows relay settings and signed entitlement cache.
package winstate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Operation struct {
	path      string
	dir, lock *os.File
	sid       *windows.SID
	attrs     *windows.SecurityAttributes
}

func Begin(ctx context.Context, path string) (*Operation, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := user.User.Sid
	sd, err := windows.SecurityDescriptorFromString("O:" + sid.String() + "D:P(A;;FA;;;" + sid.String() + ")")
	if err != nil {
		return nil, err
	}
	op := &Operation{path: path, sid: sid, attrs: &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	op.dir, err = op.open(dir, windows.OPEN_EXISTING, true)
	if err != nil {
		return nil, fmt.Errorf("open private relay directory: %w", err)
	}
	op.lock, err = op.open(filepath.Join(dir, "."+filepath.Base(path)+".lock"), windows.OPEN_ALWAYS, false)
	if err != nil {
		op.dir.Close()
		return nil, fmt.Errorf("open private relay lock: %w", err)
	}
	for {
		if err = ctx.Err(); err != nil {
			break
		}
		err = windows.LockFileEx(windows.Handle(op.lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
		if err == nil {
			return op, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
	op.Close()
	return nil, err
}

// Pin the directory against deletion during the operation. Inspect opened
// handles, never following reparse points. Set the ACL at creation time.
func (op *Operation) open(path string, mode uint32, dir bool) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access := uint32(windows.GENERIC_READ)
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if dir {
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	if mode != windows.OPEN_EXISTING {
		access |= windows.GENERIC_WRITE
	}
	h, err := windows.CreateFile(p, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, op.attrs, mode, flags, 0)
	if err != nil {
		return nil, err
	}
	if err = op.check(h, dir); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func (op *Operation) check(h windows.Handle, dir bool) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir || (!dir && info.NumberOfLinks != 1) {
		return errors.New("invalid relay file type or link")
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	trusted := func(s *windows.SID) bool {
		return s.Equals(op.sid) || dir && (s.IsWellKnown(windows.WinLocalSystemSid) || s.IsWellKnown(windows.WinBuiltinAdministratorsSid))
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !trusted(owner) {
		return errors.New("invalid relay state owner")
	}
	if !dir {
		// A later change to the parent ACL must not expose an existing token.
		control, _, err := sd.Control()
		if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
			return errors.New("relay file must have a protected DACL")
		}
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return errors.New("missing relay state DACL")
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 || ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !trusted((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
			return errors.New("use a private Windows profile directory for relay state")
		}
	}
	return nil
}

func (op *Operation) Close() error { return errors.Join(op.lock.Close(), op.dir.Close()) }

func (op *Operation) Read(limit int64) ([]byte, bool, error) {
	f, err := op.open(op.path, windows.OPEN_EXISTING, false)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit {
		return nil, false, errors.New("relay file too large")
	}
	return data, err == nil, err
}

// Write through both the temporary file and its same-directory replacement.
func (op *Operation) Write(data []byte, before func() error) error {
	tmp := op.path + "." + fmt.Sprint(time.Now().UnixNano()) + ".tmp"
	f, err := op.open(tmp, windows.CREATE_NEW, false)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(op.path)
	if err != nil {
		return err
	}
	if before != nil {
		if err = before(); err != nil {
			return err
		}
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
