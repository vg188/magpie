package update

import "fmt"

// ForkRepository is stamped only by the fork's release workflow. Official
// builds leave it empty and retain their existing signed-update behavior.
// A fork without the official signing identity cannot safely use that feed:
// it would overwrite custom functionality with an unrelated official build.
var ForkRepository string

func forkUpdateError(repository string) error {
	if repository == "" {
		return nil
	}
	return fmt.Errorf("this fork build is updated manually; download a tested build from https://github.com/%s/releases (official updates are disabled)", repository)
}
