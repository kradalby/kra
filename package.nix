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
      # Golden files: the build runs the tests.
      ./seo/testdata
    ];
  };
  vendorHash = "sha256-OouRgzbkOBEMvP/70EOXA931rq6EPrfG6/OmDVrS+y4=";
  meta = {
    description = "kradalby's webpage";
    mainProgram = "krapage";
  };
}
