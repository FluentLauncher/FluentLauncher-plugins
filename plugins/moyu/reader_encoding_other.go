//go:build !windows

package main

import "errors"

func decodeLegacyChinese(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	return "", errors.New("GBK/GB18030 decoding is only supported on Windows")
}
