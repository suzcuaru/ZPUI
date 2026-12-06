// buildtool — помощник компонентных целей build.bat (спека
// component-build-updates §2): единая с Go-кодом логика путей dist и
// генерации version.txt/manifest.json. Вызывается так:
//   go run ./cmd/buildtool manifest --component tray --version 1.0.0
//   go run ./cmd/buildtool target tray
package main

import (
	"flag"
	"fmt"
	"os"

	"zpui/internal/updater"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "manifest":
		fs := flag.NewFlagSet("manifest", flag.ExitOnError)
		root := fs.String("root", ".", "корень репозитория")
		component := fs.String("component", "", "цель: "+joinTargets())
		version := fs.String("version", "", "версия (из versions.txt)")
		_ = fs.Parse(os.Args[2:])
		if *component == "" || *version == "" {
			fail("нужны --component и --version")
		}
		id, err := updater.ResolveBuildTarget(*component)
		if err != nil || id == updater.BuildTargetFull {
			fail("цель должна быть компонентной: " + joinTargets())
		}
		spec, err := updater.ResolveComponentDist(*root, id, *version)
		if err != nil {
			fail(err.Error())
		}
		if err := updater.WriteComponentDistMeta(spec); err != nil {
			fail(err.Error())
		}
		fmt.Println(spec.DistDir)
	case "target":
		if len(os.Args) < 3 {
			fail("нужна цель")
		}
		id, err := updater.ResolveBuildTarget(os.Args[2])
		if err != nil {
			fail(err.Error())
		}
		fmt.Println(id)
	default:
		usage()
	}
}

func joinTargets() string {
	out := ""
	for i, t := range updater.BuildTargets() {
		if i > 0 {
			out += "|"
		}
		out += t
	}
	return out
}

func usage() {
	fmt.Fprintln(os.Stderr, "buildtool manifest --component <id> --version <v> [--root .] | buildtool target <name>")
	os.Exit(2)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "[ERROR] "+msg)
	os.Exit(1)
}
