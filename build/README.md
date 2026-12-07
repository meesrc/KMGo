# Build Directory

The build configuration of a Wails v3 project. The tasks are run by the Wails CLI:
`wails3 build`, `wails3 package`, `wails3 dev` (see `../Taskfile.yml`). The output goes to `../bin`.

- `config.yml` - names and version of the program, and the settings of `wails3 dev`.
- `Taskfile.yml` - tasks shared by all systems: frontend, bindings, icons.
- `windows/`, `darwin/`, `linux/` - each has the `Taskfile.yml` of its system.
- `appicon.png` - the program icon; the Linux tray icon is embedded from it and the macOS bundle icon
  (`darwin/icons.icns`, generated on a Mac) is made from it.
- `windows/icon.ico` - the icon of the Windows executable and installer, also embedded as the tray icon.
  Kept by hand, not generated.
- `windows/wails.exe.manifest` - the application manifest; it asks for administrator rights.
- `windows/info.json` - version information of the Windows executable.
- `windows/nsis/project.nsi` - the installer script (needs NSIS). `wails_tools.nsh` beside it is generated.
- `darwin/Info.plist`, `darwin/Info.dev.plist` - the plists of the macOS application bundle.
- `docker/Dockerfile.cross` - the image the tasks use to cross-compile where the system can't do it itself.

## Changing the name or version

Edit `info` in `config.yml`, then run `wails3 task common:update:build-assets`. It regenerates the
manifest, `info.json`, the plists and `wails_tools.nsh` from the Wails templates. Afterwards set
`requestedExecutionLevel` in `windows/wails.exe.manifest` back to `requireAdministrator`: the template
has `asInvoker`. `go test .` fails until that is done.
