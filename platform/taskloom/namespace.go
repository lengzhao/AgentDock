package taskloom

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The first service/tenant keeps the short path. Pin it on disk so changing
// connection names, order, or the set of accounts cannot reassign that path.
func namespace(base, tenant string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimRight(base, "/")+"\x00"+tenant)))
}

func namespaceDir(home, scope, primary string, prepare bool) (string, error) {
	root := filepath.Join(home, "taskloom")
	marker := filepath.Join(root, ".primary")
	if prepare {
		if err := ensureDirectory(root); err != nil {
			return "", err
		}
	}
	data, err := os.ReadFile(marker)
	if os.IsNotExist(err) && prepare {
		if err = pinPrimary(root, marker, primary); err != nil {
			return "", err
		}
		data, err = os.ReadFile(marker)
	}
	if err == nil {
		primary = string(data)
		if b, e := hex.DecodeString(primary); e != nil || len(b) != sha256.Size {
			return "", errors.New("invalid Taskloom workspace namespace")
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if scope == primary {
		return root, nil
	}
	for _, part := range []string{"services", scope} {
		root = filepath.Join(root, part)
		if prepare {
			if err := ensureDirectory(root); err != nil {
				return "", err
			}
		}
	}
	return root, nil
}

func pinPrimary(root, path, id string) error {
	f, err := os.CreateTemp(root, ".primary-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(id)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Link(f.Name(), path); os.IsExist(err) {
		return nil
	}
	return err
}
