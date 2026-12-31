package testutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TouchNotebook(t testing.TB, elems ...string) string {
	path := filepath.Join(elems...)
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	require.NoError(t, err)

	err = os.WriteFile(path, []byte("# Databricks notebook source"), 0o644)
	require.NoError(t, err)
	return path
}

func Touch(t testing.TB, elems ...string) string {
	path := filepath.Join(elems...)
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	require.NoError(t, err)

	f, err := os.Create(path)
	require.NoError(t, err)

	err = f.Close()
	require.NoError(t, err)
	return path
}

// WriteFile writes content to a file.
func WriteFile(t testing.TB, path, content string) {
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	require.NoError(t, err)

	f, err := os.Create(path)
	require.NoError(t, err)

	_, err = f.WriteString(content)
	require.NoError(t, err)

	err = f.Close()
	require.NoError(t, err)
}

// ReadFile reads a file and returns its content as a string.
func ReadFile(t testing.TB, path string) string {
	b, err := os.ReadFile(path)
	require.NoError(t, err)

	return string(b)
}

// statFile returns the file info for a file.
func statFile(t testing.TB, path string) os.FileInfo {
	fi, err := os.Stat(path)
	require.NoError(t, err)

	return fi
}

// AssertFileContents asserts that the file at path has the expected content.
func AssertFileContents(t testing.TB, path, expected string) bool {
	actual := ReadFile(t, path)
	return assert.Equal(t, expected, actual)
}

// AssertFileOwnerExec asserts whether the owner executable bit is set for the file at path.
func AssertFileOwnerExec(t testing.TB, path string, executable bool) bool {
	fi := statFile(t, path)
	assert.False(t, fi.Mode().IsDir(), "expected a file, got a directory")
	ownerExec := fi.Mode().Perm()&0o100 != 0
	return assert.Equal(t, executable, ownerExec, "expected owner exec bit %v for %s, got mode 0%o", executable, path, fi.Mode().Perm())
}

// AssertDirOwnerExec asserts whether the owner executable bit is set for the directory at path.
func AssertDirOwnerExec(t testing.TB, path string, executable bool) bool {
	fi := statFile(t, path)
	assert.True(t, fi.Mode().IsDir(), "expected a directory, got a file")
	ownerExec := fi.Mode().Perm()&0o100 != 0
	return assert.Equal(t, executable, ownerExec, "expected owner exec bit %v for %s, got mode 0%o", executable, path, fi.Mode().Perm())
}
