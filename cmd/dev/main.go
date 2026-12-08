// Command dev runs the same portable development tasks for people and agents.
// It uses only the standard library, so bootstrap needs only Go and Git.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	goversion "go/version"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var toolNames = []string{"golangci-lint", "oapi-codegen", "sqlc", "govulncheck"}

// Each tool module builds separately, so one tool's upgrade cannot move another's pins.
var toolModules = []string{"tools", "tools/lint"}

func main() {
	err := run(os.Args[1:])
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "dev:", err)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		os.Exit(exit.ExitCode())
	}
	os.Exit(1)
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: go run ./cmd/dev bootstrap|doctor|fmt|generate|generate-check|check|ci|run|migrate")
	}
	if _, err := os.Stat("tools/go.mod"); err != nil {
		return errors.New("run from the project root (tools/go.mod not found)")
	}
	switch args[0] {
	case "doctor":
		return doctor(args[1:])
	case "fmt":
		if err := bootstrap(); err != nil {
			return err
		}
		return execute(nil, fmtCommand(args[1:])...)
	case "migrate":
		if len(args) == 1 {
			args = append(args, "up")
		}
		return runWithDotEnv("./cmd/migrate", args[1:]...)
	}
	if len(args) != 1 {
		return fmt.Errorf("%s takes no arguments", args[0])
	}
	switch args[0] {
	case "run":
		return runWithDotEnv("./cmd/api")
	case "bootstrap":
		return bootstrap()
	case "generate":
		if err := bootstrap(); err != nil {
			return err
		}
		return generate()
	case "generate-check":
		if err := bootstrap(); err != nil {
			return err
		}
		return checkGenerated("internal/gen", generate)
	case "check", "ci":
		if err := bootstrap(); err != nil {
			return err
		}
		if err := checkGenerated("internal/gen", generate); err != nil {
			return err
		}
		if args[0] == "check" {
			formatted, err := formatChanged()
			if err != nil {
				return err
			}
			for _, name := range formatted {
				fmt.Println("formatted:", name)
			}
		}
		// Compile errors stop here, so lint and tests do not repeat them.
		if err := execute(nil, "go", "build", "./..."); err != nil {
			return err
		}
		steps := []step{
			{"lint", []string{toolPath("golangci-lint"), "run", "./..."}},
			{"test", []string{"go", "test", "-shuffle=on", "./..."}},
		}
		if args[0] == "ci" {
			// fullChecks runs the unit tests under the race detector, so ci
			// runs only lint here rather than the tests twice.
			if err := execute(nil, steps[0].argv...); err != nil {
				return err
			}
			return fullChecks()
		}
		if err := runSteps(func(argv ...string) error { return execute(nil, argv...) }, steps...); err != nil {
			return err
		}
		fmt.Println("Fast check passed. Integration, race, vulnerabilities and containers were not checked; run go run ./cmd/dev ci for those gates.")
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

type step struct {
	name string
	argv []string
}

func runSteps(run func(argv ...string) error, steps ...step) error {
	var failed []string
	for _, s := range steps {
		if err := run(s.argv...); err != nil {
			failed = append(failed, s.name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("check failed: %s", strings.Join(failed, ", "))
	}
	return nil
}

func fmtCommand(targets []string) []string {
	if len(targets) == 0 {
		targets = []string{"./..."}
	}
	return append([]string{toolPath("golangci-lint"), "fmt"}, targets...)
}

// formatChanged formats only changed Go files, since golangci-lint fmt has no
// cache. It never uses --fix, which would also apply semantic linter fixes.
func formatChanged() ([]string, error) {
	var lists [][]byte
	for _, argv := range [][]string{
		{"git", "ls-files", "-z", "--modified", "--others", "--exclude-standard"},
		{"git", "diff", "--cached", "--name-only", "--relative", "-z"},
	} {
		out, err := exec.Command(argv[0], argv[1:]...).Output() //#nosec G204 -- fixed argv
		if err != nil {
			// Without Git, lint still reports any formatting drift.
			return nil, nil
		}
		lists = append(lists, out)
	}
	files := changedGoFiles(lists...)
	before := make([][]byte, len(files))
	for i, name := range files {
		var err error
		if before[i], err = os.ReadFile(name); err != nil { //#nosec G304 -- paths from git
			return nil, err
		}
	}
	// Batches keep each command line far below the Windows limit of 32k.
	for batch := range slices.Chunk(files, 100) {
		if err := execute(nil, fmtCommand(batch)...); err != nil {
			return nil, err
		}
	}
	var changed []string
	for i, name := range files {
		after, err := os.ReadFile(name) //#nosec G304 -- paths from git
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(before[i], after) {
			changed = append(changed, name)
		}
	}
	return changed, nil
}

func changedGoFiles(lists ...[]byte) []string {
	var files []string
	seen := map[string]bool{}
	for _, list := range lists {
		for name := range strings.SplitSeq(string(list), "\x00") {
			if seen[name] || !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, "internal/gen/") {
				continue
			}
			seen[name] = true
			if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() {
				files = append(files, name)
			}
		}
	}
	return files
}

// bootstrap downloads the application's modules, so a hosted environment can
// work offline after setup, and builds the pinned tools. Each step has its own
// stamp, so an application dependency bump does not rebuild the tools.
func bootstrap() error {
	if err := os.MkdirAll("bin", 0o750); err != nil {
		return err
	}
	modStamp, err := stampFiles("go.mod", "go.sum")
	if err != nil {
		return err
	}
	if !stampMatches("bin/.mod-stamp", modStamp) {
		if err := execute(nil, "go", "mod", "download"); err != nil {
			return err
		}
		if err := os.WriteFile("bin/.mod-stamp", modStamp, 0o600); err != nil {
			return err
		}
	}
	stamp, err := toolsStamp()
	if err != nil {
		return err
	}
	if stampMatches("bin/.tools-stamp", stamp) && toolsExist() {
		return nil
	}
	for _, dir := range toolModules {
		// Each module builds with its own pinned toolchain, as CI does.
		toolchain, err := pinnedToolchain(dir)
		if err != nil {
			return err
		}
		// -o is resolved inside -C; the trailing slash makes it a directory.
		bin, err := filepath.Rel(dir, "bin")
		if err != nil {
			return err
		}
		if err := execute([]string{"GOTOOLCHAIN=" + toolchain}, "go", "-C", dir, "build", "-o", filepath.ToSlash(bin)+"/", "tool"); err != nil {
			return err
		}
	}
	if err := os.WriteFile("bin/.tools-stamp", stamp, 0o600); err != nil {
		return err
	}
	fmt.Println("Pinned tools are ready in bin/. Run: go run ./cmd/dev check")
	return nil
}

func stampMatches(name string, stamp []byte) bool {
	existing, err := os.ReadFile(name) //#nosec G304 -- fixed stamp paths
	return err == nil && bytes.Equal(existing, stamp)
}

func pinnedToolchain(dir string) (string, error) {
	name := filepath.Join(dir, "go.mod")
	content, err := os.ReadFile(name) //#nosec G304 -- fixed tool module paths
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(content)) {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "toolchain" && strings.HasPrefix(fields[1], "go") {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("%s must pin a toolchain for reproducible tools", filepath.ToSlash(name))
}

// toolsStamp covers only what the tool builds read: each tool module's go.mod
// (which also pins its toolchain) and go.sum, and the target platform.
func toolsStamp() ([]byte, error) {
	var names []string
	for _, dir := range toolModules {
		names = append(names, dir+"/go.mod", dir+"/go.sum")
	}
	return stampFiles(names...)
}

func stampFiles(names ...string) ([]byte, error) {
	h := sha256.New()
	for _, name := range names {
		data, err := os.ReadFile(name) //#nosec G304 -- fixed repository paths
		if err != nil {
			return nil, err
		}
		_, _ = h.Write(data)
	}
	_, _ = fmt.Fprintf(h, "%s/%s", runtime.GOOS, runtime.GOARCH)
	return fmt.Appendf(nil, "%x\n", h.Sum(nil)), nil
}

func toolsExist() bool {
	for _, name := range toolNames {
		info, err := os.Stat(toolPath(name))
		if err != nil || info.IsDir() {
			return false
		}
	}
	return true
}

func toolPath(name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(".", "bin", name)
}

func generate() error {
	if err := checkMigrationVersions("migrations"); err != nil {
		return err
	}
	runSQLC, err := needsSQLC()
	if err != nil {
		return err
	}
	if runSQLC {
		if err := execute(nil, toolPath("sqlc"), "generate"); err != nil {
			return err
		}
	} else if err := os.RemoveAll(filepath.Join("internal", "gen", "db")); err != nil {
		// No queries left: stale query code must not outlive its sources.
		return err
	}
	return execute(nil, toolPath("oapi-codegen"), "--config", "api/oapi-codegen.yaml", "api/openapi.yaml")
}

// needsSQLC reports whether sqlc has anything to build: a sqlc config and a
// .sql file outside migrations/, internal/gen, .git, bin, node_modules, vendor
// and nested modules. It errs towards running sqlc, which reports its own
// errors; only a project with no queries at all skips it.
func needsSQLC() (bool, error) {
	config := false
	for _, name := range []string{"sqlc.yaml", "sqlc.yml", "sqlc.json"} {
		if _, err := os.Stat(name); err == nil {
			config = true
		}
	}
	if !config {
		return false, nil
	}
	found := errors.New("found")
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path != "." && d != nil && d.IsDir() {
				return filepath.SkipDir // unreadable: not part of the build
			}
			return err
		}
		if d.IsDir() {
			if path == "." {
				return nil
			}
			switch filepath.ToSlash(path) {
			case ".git", "bin", "migrations", "internal/gen", "node_modules", "vendor":
				return filepath.SkipDir
			}
			// Another module, such as an agent's worktree, is not this project.
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".sql") {
			return found
		}
		return nil
	})
	if errors.Is(err, found) {
		return true, nil
	}
	return false, err
}

// Separate worktrees may allocate the same next migration number.
func checkMigrationVersions(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	versions := map[uint64]string{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			continue
		}
		version, err := strconv.ParseUint(prefix, 10, 64)
		if err != nil {
			continue
		}
		if previous, exists := versions[version]; exists {
			return fmt.Errorf("duplicate migration version %d: %s and %s; renumber the unapplied migration, then regenerate", version, previous, entry.Name())
		}
		versions[version] = entry.Name()
	}
	return nil
}

// checkGenerated compares content, not git's diff, so correct uncommitted output passes.
func checkGenerated(dir string, regenerate func() error) error {
	before, err := snapshot(dir)
	if err != nil {
		return err
	}
	if err := regenerate(); err != nil {
		return err
	}
	after, err := snapshot(dir)
	if err != nil {
		return err
	}
	var changed []string
	for name, content := range before {
		current, exists := after[name]
		if !exists || !bytes.Equal(content, current) {
			changed = append(changed, name)
		}
	}
	for name := range after {
		if _, exists := before[name]; !exists {
			changed = append(changed, name)
		}
	}
	if len(changed) > 0 {
		slices.Sort(changed)
		return fmt.Errorf("generated code was stale (regenerated below); review and include these changes:\n%s", strings.Join(changed, "\n"))
	}
	return nil
}

func snapshot(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("generated files must not be symlinks: %s", path)
		}
		content, err := root.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.Join(dir, path)] = content
		return nil
	})
	return files, err
}

// generatorTest runs when present.
const generatorTest = "cmd/forge/generator_test.go"

func fullChecks() error {
	if err := doctor([]string{"-integration", "-race", "-containers"}); err != nil {
		return err
	}
	for _, command := range fullCommands() {
		if err := execute([]string{"CGO_ENABLED=1"}, command...); err != nil {
			return err
		}
	}
	fmt.Println("Full local checks passed. CI also tests the minimum supported Go release.")
	return nil
}

func fullCommands() [][]string {
	commands := [][]string{{toolPath("govulncheck"), "./..."}}
	for _, dir := range toolModules {
		commands = append(commands, []string{toolPath("govulncheck"), "-C", dir, "tool"})
	}
	commands = append(commands,
		[]string{"go", "test", "-race", "-shuffle=on", "./..."},
		// Each integration test binary starts its own Postgres container;
		// -p=2 keeps Docker Desktop from starting many at once, as the
		// testing guide advises.
		[]string{"go", "test", "-tags", "integration", "-race", "-count=1", "-p=2", "./..."},
		[]string{"go", "test", "-tags", "e2e", "-count=1", "-timeout", "15m", "./cmd/api"},
	)
	if _, err := os.Stat(generatorTest); err == nil {
		commands = append(commands, []string{"go", "test", "-tags", "generator", "-count=1", "./cmd/forge"})
	}
	// The e2e test already built deployments/Dockerfile through Compose.
	return append(commands,
		[]string{"docker", "compose", "config", "--quiet"},
		[]string{"docker", "compose", "pull", "--quiet"},
	)
}

func doctor(args []string) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	integration := flags.Bool("integration", false, "require Docker or FORGE_TEST_DATABASE_URL")
	race := flags.Bool("race", false, "require a C compiler for race tests")
	containers := flags.Bool("containers", false, "require a running Docker daemon and Compose")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("doctor accepts flags only")
	}
	fmt.Printf("Go: %s (%s/%s)\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	minimum, err := checkGoVersion(runtime.Version())
	if err != nil {
		return err
	}
	fmt.Printf("Project minimum: %s; GOTOOLCHAIN=%s\n", minimum, os.Getenv("GOTOOLCHAIN"))
	_, gitErr := exec.LookPath("git")
	fmt.Printf("Git: %s\n", capability(gitErr == nil))
	fmt.Printf("Pinned tools: %s (bootstrap installs missing tools)\n", capability(toolsExist()))
	dockerOK := probe("docker", "info", "--format", "{{.ServerVersion}}") == nil
	composeOK := probe("docker", "compose", "version") == nil
	fmt.Printf("Docker daemon: %s; Compose: %s\n", capability(dockerOK), capability(composeOK))
	external := os.Getenv("FORGE_TEST_DATABASE_URL") != ""
	fmt.Printf("External test Postgres: %s (connectivity and CREATEDB permission are checked by integration tests)\n", capability(external))
	cc, err := exec.Command("go", "env", "CC").Output()
	compilerOK := false
	if err == nil {
		parts := strings.Fields(strings.TrimSpace(string(cc)))
		if len(parts) > 0 {
			_, err = exec.LookPath(parts[0])
			compilerOK = err == nil
		}
	}
	fmt.Printf("C compiler for race tests: %s\n", capability(compilerOK))
	if gitErr != nil {
		return errors.New("git is required")
	}
	if *integration && !external && !dockerOK {
		return errors.New("integration tests need a running Docker daemon or FORGE_TEST_DATABASE_URL")
	}
	if *race && !compilerOK {
		return errors.New("race tests require a C compiler; install it or run this gate in CI")
	}
	if *containers && (!dockerOK || !composeOK) {
		return errors.New("container checks require a running Docker daemon and Compose")
	}
	return nil
}

func checkGoVersion(running string) (string, error) {
	content, err := os.ReadFile("go.mod")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(content)) {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "go" {
			continue
		}
		minimum := "go" + fields[1]
		if !goversion.IsValid(minimum) {
			return "", errors.New("invalid Go version in go.mod")
		}
		// Development builds may lack a comparable version; go enforces go.mod anyway.
		if goversion.IsValid(running) && goversion.Compare(running, minimum) < 0 {
			return minimum, fmt.Errorf("%s is older than project minimum %s; install a supported Go release or enable GOTOOLCHAIN=auto", running, minimum)
		}
		return minimum, nil
	}
	return "", errors.New("go.mod has no go directive")
}

func capability(ok bool) string {
	if ok {
		return "available"
	}
	return "unavailable"
}

func probe(argv ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, argv[0], argv[1:]...).Run() //#nosec G204 G702 -- fixed diagnostic commands
}

// runWithDotEnv builds pkg and runs it with the .env variables that the
// environment does not already set. It runs the binary itself rather than
// go run, which dies on SIGTERM without passing it on and would leave the
// program running.
func runWithDotEnv(pkg string, args ...string) error {
	noteMissingDotEnv(os.Stderr, ".env")
	env, err := loadDotEnv(".env")
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "dev-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	bin := filepath.Join(dir, filepath.Base(pkg))
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if err := execute(env, "go", "build", "-o", bin, pkg); err != nil {
		return err
	}
	return executeForwardingTerm(env, append([]string{bin}, args...)...)
}

// executeForwardingTerm runs argv like execute and passes SIGINT and SIGTERM
// sent to dev on to the child, so the child never outlives dev holding its
// port. Ctrl+C reaches the child through the process group as well; the API
// keeps its signal handler until it returns, so the second SIGINT is absorbed
// and dev, which only waits, outlives the drain and keeps its logs before the
// prompt. On Windows the child receives console events itself, SIGTERM stands
// for console close, logoff and shutdown, and a process cannot be sent either.
func executeForwardingTerm(env []string, argv ...string) error {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer func() {
		signal.Stop(signals)
		close(signals)
	}()
	return executeWith(env, func(p *os.Process) {
		for sig := range signals {
			if runtime.GOOS != "windows" {
				_ = p.Signal(sig)
			}
		}
	}, argv...)
}

// noteMissingDotEnv says why a run without name starts with production
// defaults, before their errors appear without mentioning the file.
func noteMissingDotEnv(w io.Writer, name string) {
	if _, err := os.Stat(name); errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintf(w, "no %s found; copy .env.example to %s for development\n", name, name)
	}
}

func loadDotEnv(name string) ([]string, error) {
	src, err := os.ReadFile(name) //#nosec G304 -- fixed project file
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	env, err := parseDotEnv(string(src))
	if err != nil {
		return nil, err
	}
	var unset []string
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if _, set := os.LookupEnv(key); !set {
			unset = append(unset, kv)
		}
	}
	return unset, nil
}

// parseDotEnv keeps quoted values verbatim and strips " #" comments from unquoted ones.
func parseDotEnv(src string) ([]string, error) {
	var env []string
	for i, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			line = strings.TrimSpace(rest)
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !validEnvKey(key) {
			return nil, fmt.Errorf(".env line %d: want KEY=VALUE with KEY matching [A-Za-z_][A-Za-z0-9_]*", i+1)
		}
		value, err := dotEnvValue(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf(".env line %d: %w", i+1, err)
		}
		env = append(env, key+"="+value)
	}
	return env, nil
}

func dotEnvValue(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if quote := value[0]; quote == '"' || quote == '\'' {
		end := strings.IndexByte(value[1:], quote)
		if end < 0 {
			return "", fmt.Errorf("unterminated %c quote", quote)
		}
		if rest := strings.TrimSpace(value[end+2:]); rest != "" && !strings.HasPrefix(rest, "#") {
			return "", fmt.Errorf("unexpected text after the quoted value: %s", rest)
		}
		return value[1 : end+1], nil
	}
	if i := strings.Index(value, " #"); i >= 0 {
		value = value[:i]
	}
	if i := strings.Index(value, "\t#"); i >= 0 {
		value = value[:i]
	}
	return strings.TrimSpace(value), nil
}

func validEnvKey(key string) bool {
	for i, r := range key {
		if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return key != ""
}

func execute(env []string, argv ...string) error {
	return executeWith(env, nil, argv...)
}

// executeWith runs argv; while it runs, started (when set) gets the process in
// a goroutine that is not waited for.
func executeWith(env []string, started func(*os.Process), argv ...string) error {
	fmt.Println("$", strings.Join(argv, " "))
	cmd := exec.Command(argv[0], argv[1:]...) //#nosec G204 G702 -- fixed development commands, no shell
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	cmd.Env = append(os.Environ(), env...)
	err := cmd.Start()
	if err == nil {
		if started != nil {
			go started(cmd.Process)
		}
		err = cmd.Wait()
	}
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(argv[0]), err)
	}
	return nil
}
