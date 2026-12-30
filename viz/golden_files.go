package viz

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// GoldenFileManager manages golden file snapshots for test cases.
type GoldenFileManager struct {
	baseDir string // Base directory for golden files
}

// NewGoldenFileManager creates a new golden file manager.
func NewGoldenFileManager(baseDir string) *GoldenFileManager {
	return &GoldenFileManager{
		baseDir: baseDir,
	}
}

// suite opens a directory relative to the configured root. Root operations
// also enforce containment when a path component is a symlink.
func (gfm *GoldenFileManager) suite(id string, create bool) (*os.Root, error) {
	name := sanitizeName(id)
	if name == "" || name == "." || name == ".." {
		return nil, fmt.Errorf("invalid suite name %q", name)
	}
	if create {
		if err := os.MkdirAll(gfm.baseDir, 0700); err != nil {
			return nil, err
		}
	}
	base, err := os.OpenRoot(gfm.baseDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = base.Close() }()
	if create {
		if err := base.Mkdir(name, 0700); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	return base.OpenRoot(name)
}

const goldenSuffix = ".golden.json"

// Save writes test output to the suite directory.
func (gfm *GoldenFileManager) Save(suiteID, testName string, output map[string]any) error {
	data, err := json.MarshalIndent(output, "", "  ")
	if err != nil {
		return err
	}
	suite, err := gfm.suite(suiteID, true)
	if err != nil {
		return err
	}
	defer func() { _ = suite.Close() }()
	file, err := suite.OpenFile(sanitizeName(testName)+goldenSuffix, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

// Load reads the expected output for a test.
func (gfm *GoldenFileManager) Load(suiteID, testName string) (map[string]any, error) {
	suite, err := gfm.suite(suiteID, false)
	if err != nil {
		return nil, fmt.Errorf("golden file does not exist: %w", err)
	}
	defer func() { _ = suite.Close() }()
	file, err := suite.Open(sanitizeName(testName) + goldenSuffix)
	if err != nil {
		return nil, fmt.Errorf("golden file does not exist: %w", err)
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	var output map[string]any
	if err = json.Unmarshal(data, &output); err != nil {
		return nil, err
	}
	return output, nil
}

// Exists checks for a saved test result.
func (gfm *GoldenFileManager) Exists(suiteID, testName string) bool {
	suite, err := gfm.suite(suiteID, false)
	if err != nil {
		return false
	}
	defer func() { _ = suite.Close() }()
	_, err = suite.Stat(sanitizeName(testName) + goldenSuffix)
	return err == nil
}

// Delete removes one saved result if present.
func (gfm *GoldenFileManager) Delete(suiteID, testName string) error {
	suite, err := gfm.suite(suiteID, false)
	if err == nil {
		defer func() { _ = suite.Close() }()
		err = suite.Remove(sanitizeName(testName) + goldenSuffix)
	}
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// List returns the saved names in lexical order.
func (gfm *GoldenFileManager) List(suiteID string) ([]string, error) {
	suite, err := gfm.suite(suiteID, false)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = suite.Close() }()
	dir, err := suite.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), goldenSuffix) {
			names = append(names, strings.TrimSuffix(entry.Name(), goldenSuffix))
		}
	}
	sort.Strings(names)
	return names, nil
}

// getPath generates the file path for a golden file.
func (gfm *GoldenFileManager) getPath(suiteID, testName string) string {
	sanitizedSuite := sanitizeName(suiteID)
	sanitizedTest := sanitizeName(testName)
	if sanitizedSuite == "" || sanitizedSuite == "." || sanitizedSuite == ".." {
		return ""
	}
	filename := sanitizedTest + goldenSuffix
	return filepath.Join(gfm.baseDir, sanitizedSuite, filename)
}

// sanitizeName sanitizes a name for use in a file path.
func sanitizeName(name string) string {
	// Replace invalid characters with underscores
	replacer := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
		" ", "_",
	)
	return replacer.Replace(name)
}

// GetPath returns the file system path for a golden file.
func (gfm *GoldenFileManager) GetPath(suiteID, testName string) string {
	return gfm.getPath(suiteID, testName)
}

// LoadOrCreate loads a golden file if it exists, or creates it if it doesn't.
// Returns the loaded/created output, whether it was newly created, and any error.
func (gfm *GoldenFileManager) LoadOrCreate(suiteID, testName string, output map[string]any) (map[string]any, bool, error) {
	// Check if file exists first
	if gfm.Exists(suiteID, testName) {
		// Load existing golden file
		expected, err := gfm.Load(suiteID, testName)
		if err != nil {
			return nil, false, err
		}
		return expected, false, nil // Loaded existing
	}

	// Save as new golden file
	if err := gfm.Save(suiteID, testName, output); err != nil {
		return nil, false, err
	}

	return output, true, nil // Created new
}

// Compare compares actual output with golden file and returns differences.
func (gfm *GoldenFileManager) Compare(suiteID, testName string, actual map[string]any) ([]Diff, error) {
	expected, err := gfm.Load(suiteID, testName)
	if err != nil {
		return nil, err
	}

	// Use TestRunner's comparison logic
	runner := &TestRunner{}
	diffs := runner.compareOutputs(expected, actual)

	return diffs, nil
}

// Update updates a golden file with new output.
// This is the same as Save but more explicit for update operations.
func (gfm *GoldenFileManager) Update(suiteID, testName string, output map[string]any) error {
	return gfm.Save(suiteID, testName, output)
}

// UpdateAll updates all golden files for a suite based on test results.
func (gfm *GoldenFileManager) UpdateAll(results []TestRun) error {
	for i := range results {
		if err := gfm.Save(results[i].SuiteID, results[i].TestName, results[i].Actual); err != nil {
			return fmt.Errorf("failed to update golden file for %s: %w", results[i].TestName, err)
		}
	}
	return nil
}
