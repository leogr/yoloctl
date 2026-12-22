package main

// storageCacheRemedy distinguishes the separate cache from legacy layer data.
// It describes explicit user actions; preflight never clears either itself.
func storageCacheRemedy(space string) string {
	return "separate cache: stop BOX, then yoloctl box cache clear BOX --space " + space + " (ordinary recreate keeps it); caches in the layer: yoloctl box recreate BOX --space " + space + " discards non-bound files and moves caches out; inside the box: go clean -cache -modcache, npm cache clean --force, pip cache purge, or rm -rf ~/.cargo/registry/cache"
}
