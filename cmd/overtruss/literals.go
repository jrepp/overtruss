package main

const (
	flagRoot     = "--root"
	flagRegistry = "--registry"
	flagCoverage = "--coverage"
	flagOut      = "--out"

	registryMismatchDetail  = "produced under a different registry"
	coverageScopeCleanState = "clean"

	wholeModulePattern    = "./..."
	privateFileMode       = 0o600
	privateDirMode        = 0o750
	stateReasonCapacity   = 3
	checkDetailLimit      = 90
	auditSampleLimit      = 150
	auditDetailLimit      = 400
	coverageDetailLimit   = 120
	packageNameLimit      = 100
	millisecondsPerSecond = 1000
	reportLineWidth       = 80
	baselineExampleLimit  = 3
	ungovernedIssueLimit  = 5
	compileErrorLimit     = 160
	toolFailureLimit      = 300
	toolOutputTailLimit   = 400
)

// moduleManifestFile is the conventional name of a Go module manifest.
const moduleManifestFile = "go.mod"

// goWorkFile is the conventional name of a Go workspace file.
const goWorkFile = "go.work"

// cargoManifestFile is the conventional name of a Rust workspace or package
// manifest.
const cargoManifestFile = "Cargo.toml"

// noGoModuleReason leaves the Go trusses out of an audit whose root holds no
// Go module: they do not apply there, and their workers would only fail.
const noGoModuleReason = "not applicable: no Go module here"
