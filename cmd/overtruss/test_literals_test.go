package main

const (
	testCoveragePackage  = "pkg/covered"
	testCovTruss         = "go.cov.case-001"
	testTruss001         = "go.t.case-001"
	testTruss002         = "go.t.case-002"
	testTruss003         = "go.t.case-003"
	testTruss009         = "go.t.case-009"
	testTruss012         = "go.t.case-012"
	testSuppressions     = "go.governance.record-suppressions"
	testCoverageTarget   = "go.testing.package-coverage-target"
	testPackageApp       = "cmd/app"
	testInternalA        = "internal/a"
	testInternalB        = "internal/b"
	testRootEnv          = "ROOT"
	testStaleLabel       = "STALE"
	testHoldLabel        = "last check: hold"
	testStalePrefix      = "last check: STALE"
	testRegistryMismatch = registryMismatchDetail
	testThreeGroups      = "(3 groups)"
	testOtherJSON        = "other.json"
	testExampleF         = "example/f"
	testMissingF         = "example/missing-f"
	testRepoRoot         = "/repo"
	testPathInternalA    = "./internal/a"
	testPathA            = "./a"
	testPathApp          = "./cmd/app"
	testABFile           = "a/b/x.go"
	testLintClean        = coverageScopeCleanState
	testRegistryFile     = "registry.yml"
	testHeadSHA          = "abc"
	testReviewSystem     = "forge"
)
