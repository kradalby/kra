# callPackage-style, so `.override { buildGoModule = …; }` swaps the Go.
{ lib, buildGoModule }:
buildGoModule {
  pname = "krapage";
  version = "0-unstable-2026-12-01";
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      (lib.fileset.fileFilter (f: f.hasExt "go") ./.)
      ./data/salary.yaml
    ];
  };
  vendorHash = "sha256-GYCAUM3+j72swkJSihiHDFz8T93OqvxyWvyahetL32U=";
  meta = {
    description = "kradalby's webpage";
    mainProgram = "krapage";
  };
}
