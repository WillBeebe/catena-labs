// Package basic implements the W01-W05 WriteBasic calibration shard
// for the offline Catena Model Decathlon evaluation lab.
//
// It exports Cases() []wire.Pack and Grader() wire.Domain with zero init()
// registration, zero network/os/exec dependencies in production code, and
// strict separation between declarative fixture authoring and independent
// compiled-receipt grading.
package basic

//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package w01ref -func CompatRoute -route /compat -force -o internal/w01ref/compat_gen.go refs/w01_compat.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package w01mut -func CompatRoute -route /compat -force -o internal/w01mut/compat_gen.go refs/w01_mut_wildcard.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package w02ref -force -o internal/w02ref/clamp_gen.go refs/w02_clamp.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package w02mut -force -o internal/w02mut/clamp_gen.go refs/w02_mut_unsigned.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package w03ref -force -o internal/w03ref/argmax_gen.go refs/w03_argmax.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package w03mut -force -o internal/w03mut/argmax_gen.go refs/w03_mut_last_tie.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -html -package w04ref -force -o internal/w04ref/status_gen.go refs/w04_status.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -html -package w04mut -force -o internal/w04mut/status_gen.go refs/w04_mut_static.fari"
//go:generate sh -c "GOWORK=off GOPROXY=off go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric app -experimental-app -profile go -target go_lib -package w05ref -force -o internal/w05ref/optional_gen.go refs/w05_optional.fari"

import _ "embed"

var (
	//go:embed refs/w01_compat.fari
	refW01CompatFari string
	//go:embed refs/w01_mut_wildcard.fari
	refW01MutWildcardFari string
	//go:embed refs/w02_clamp.fari
	refW02ClampFari string
	//go:embed refs/w02_mut_unsigned.fari
	refW02MutUnsignedFari string
	//go:embed refs/w03_argmax.fari
	refW03ArgmaxFari string
	//go:embed refs/w03_mut_last_tie.fari
	refW03MutLastTieFari string
	//go:embed refs/w04_style.fari
	refW04StyleFari string
	//go:embed refs/w04_status.fari
	refW04StatusFari string
	//go:embed refs/w04_mut_static.fari
	refW04MutStaticFari string
	//go:embed internal/w04ref/style.css
	refW04StyleCSS string
	//go:embed refs/w05_optional.fari
	refW05OptionalFari string
	//go:embed refs/w05_broken.fari
	refW05BrokenFari string
)

// PinnedCompilerDep identifies the offline Fari compiler module version from go.mod.
const PinnedCompilerDep = "github.com/WillBeebe/fari/wire v0.3.2"

// PinnedW05DiagCode is the exact diagnostic code emitted by pinned faric on refs/w05_broken.fari.
const PinnedW05DiagCode = "F5-COVER"

// PinnedW05DiagSummary is the path-neutral diagnostic message emitted by pinned faric on refs/w05_broken.fari.
const PinnedW05DiagSummary = "F5-COVER non-exhaustive match on scrutinee type Option<Int64> (line 7, col 3)"
