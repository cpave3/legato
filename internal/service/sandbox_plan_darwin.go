package service

// A Mac's own places, beside the ones every system shares (sandbox_plan.go).

// platformToolchainsRW are the package and build caches tools keep under
// ~/Library on a Mac, read-write: Go's build cache, pnpm's home and store,
// pip, Poetry, Playwright, Yarn, node-gyp, TypeScript, Deno.
var platformToolchainsRW = []string{"Library/Caches/go-build", "Library/pnpm", "Library/Caches/pnpm", "Library/Caches/pip",
	"Library/Caches/pypoetry", "Library/Caches/ms-playwright", "Library/Caches/Yarn", "Library/Caches/node-gyp",
	"Library/Caches/typescript", "Library/Caches/deno"}

// platformForbidden are the folders of a Mac's home that hold credentials
// or the person's private data, never shown even inside a mount that holds
// them: the keychains, password managers (1Password's agent socket), browser
// profiles and cookies, mail and messages.
var platformForbidden = []string{"Library/Keychains", "Library/Cookies", "Library/Application Support/1Password",
	"Library/Group Containers/2BUA8C4S2C.com.1password", "Library/Application Support/Google/Chrome",
	"Library/Application Support/Firefox", "Library/Application Support/Arc", "Library/Application Support/BraveSoftware",
	"Library/Safari", "Library/Mail", "Library/Messages", "Library/Containers/com.docker.docker"}
