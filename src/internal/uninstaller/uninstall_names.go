//go:build windows || darwin

package uninstaller

// Product-name matching must not claim common or vendor-wide locations.
var forbiddenGenericTokens = map[string]bool{
	"microsoft": true, "windows": true, "system": true, "common": true,
	"program": true, "programs": true, "software": true, "tools": true,
	"tool": true, "app": true, "apps": true, "data": true, "local": true,
	"roaming": true, "temp": true, "cache": true, "bin": true, "lib": true,
	"google": true, "adobe": true, "nvidia": true, "intel": true, "amd": true,
	"tencent": true, "bytedance": true, "alibaba": true, "baidu": true,
	"apple": true, "oracle": true, "jetbrains": true, "mozilla": true,
	"python": true, "node": true, "nodejs": true, "java": true,
	"users": true, "public": true, "default": true, "desktop": true,
	"documents": true, "downloads": true, "packages": true, "runtime": true,
	"launcher": true, "client": true, "server": true, "service": true, "helper": true,
	"main": true, "run": true, "start": true, "launch": true, "application": true,
	"appdata": true, "programdata": true, "preferences": true, "config": true,
}
