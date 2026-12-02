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
      ./htmxjs/htmx.min.js
      ./htmxsse/hx-sse.min.js
      # Golden files: the build runs the tests.
      ./html/testdata
      ./seo/testdata
    ];
  };
  vendorHash = "sha256-PEafgjRVz9euT4qH1iUa8jxXmybyLFlXeB2r241jtwo=";
  meta = {
    description = "kradalby's webpage";
    mainProgram = "krapage";
  };
}
