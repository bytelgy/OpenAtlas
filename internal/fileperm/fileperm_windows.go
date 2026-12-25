//go:build windows

package fileperm

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// currentUserSID returns the string SID of the user owning the current process.
func currentUserSID() (string, error) {
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("get token user: %w", err)
	}
	if tu == nil || tu.User.Sid == nil {
		return "", fmt.Errorf("get token user: empty SID")
	}
	return tu.User.Sid.String(), nil
}

// applyPrivateDACL builds a protected SDDL DACL granting full control only to
// SYSTEM, Builtin Administrators and the current user, then writes it to path.
func applyPrivateDACL(path string) error {
	userSID, err := currentUserSID()
	if err != nil {
		return err
	}
	// D:P marks the DACL as protected (inheritance from the parent is removed);
	// OICI makes the entries inheritable by child objects (folders/files).
	sddl := fmt.Sprintf("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;%s)", userSID)
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("build security descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("extract DACL: %w", err)
	}
	if dacl == nil {
		return fmt.Errorf("build security descriptor: empty DACL")
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil,
	); err != nil {
		return fmt.Errorf("set DACL on %s: %w", path, err)
	}
	return nil
}

// PrivateDACLString returns the SDDL form of the current DACL on path. It is
// exposed for diagnostics and verification in tests.
func PrivateDACLString(path string) (string, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", err
	}
	if sd == nil {
		return "", nil
	}
	return sd.String(), nil
}

func secureDir(path string) error {
	return applyPrivateDACL(path)
}

func secureFile(path string) error {
	return applyPrivateDACL(path)
}