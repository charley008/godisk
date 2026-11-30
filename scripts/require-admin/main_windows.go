package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	manifestType = windows.RT_MANIFEST
	manifestID   = windows.CREATEPROCESS_MANIFEST_RESOURCE_ID
	kernel32     = windows.NewLazySystemDLL("kernel32.dll")
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: require-admin goDisk.exe")
		os.Exit(2)
	}
	path, err := filepath.Abs(os.Args[1])
	if err == nil {
		err = requireAdmin(path)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func requireAdmin(path string) error {
	manifest, language, err := readManifest(path)
	if err != nil {
		return err
	}
	const trust = `  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="requireAdministrator" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
`
	const endAssembly = "</assembly>"
	if bytes.Count(manifest, []byte(endAssembly)) != 1 || bytes.Contains(manifest, []byte("requestedExecutionLevel")) {
		return fmt.Errorf("unexpected MyGo application manifest in %s", path)
	}
	manifest = bytes.Replace(manifest, []byte(endAssembly), []byte(trust+endAssembly), 1)
	if err := updateManifest(path, manifest, language); err != nil {
		return err
	}
	embedded, embeddedLanguage, err := readManifest(path)
	if err != nil {
		return err
	}
	if embeddedLanguage != language || !bytes.Equal(embedded, manifest) {
		return fmt.Errorf("embedded manifest verification failed for %s", path)
	}
	return nil
}

func readManifest(path string) ([]byte, uint16, error) {
	module, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_AS_DATAFILE)
	if err != nil {
		return nil, 0, fmt.Errorf("LoadLibraryEx: %w", err)
	}
	defer windows.FreeLibrary(module)
	var languages []uint16
	callback := windows.NewCallback(func(_ windows.Handle, _, _ uintptr, language uint16, _ uintptr) uintptr {
		languages = append(languages, language)
		return 1
	})
	ok, _, err := kernel32.NewProc("EnumResourceLanguagesW").Call(uintptr(module), uintptr(manifestType), uintptr(manifestID), callback, 0)
	if ok == 0 {
		return nil, 0, fmt.Errorf("EnumResourceLanguagesW: %w", err)
	}
	if len(languages) != 1 {
		return nil, 0, fmt.Errorf("expected a single MyGo manifest language, got %d", len(languages))
	}
	resource, err := windows.FindResource(module, manifestID, manifestType)
	if err != nil {
		return nil, 0, err
	}
	data, err := windows.LoadResourceData(module, resource)
	return bytes.Clone(data), languages[0], err
}

func updateManifest(path string, data []byte, language uint16) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, _, err := kernel32.NewProc("BeginUpdateResourceW").Call(uintptr(unsafe.Pointer(name)), 0)
	if handle == 0 {
		return fmt.Errorf("BeginUpdateResourceW: %w", err)
	}
	end := kernel32.NewProc("EndUpdateResourceW")
	ok, _, err := kernel32.NewProc("UpdateResourceW").Call(handle, uintptr(manifestType), uintptr(manifestID), uintptr(language), uintptr(unsafe.Pointer(unsafe.SliceData(data))), uintptr(len(data)))
	if ok == 0 {
		end.Call(handle, 1)
		return fmt.Errorf("UpdateResourceW: %w", err)
	}
	ok, _, err = end.Call(handle, 0)
	if ok == 0 {
		return fmt.Errorf("EndUpdateResourceW: %w", err)
	}
	return nil
}
