{
  description = "kra - webpage and helper modules";

  # Pins live in .tack/pins.toml (`recomposable = true`); flake.nix only declares
  # placeholders so plain flakes can `follows` them (manic-systems/tack#260).
  inputs = {
    empty = {
      url = "file+https://raw.githubusercontent.com/NixOS/nixpkgs/619c39f6eac5d1ed6b8f073a9414baf7034b2356/nixos/tests/empty-file";
      flake = false;
    };
    nixpkgs.follows = "empty";
    go.follows = "empty";
    flake-utils.follows = "empty";
  };

  outputs =
    { self, ... }@args:
    let
      inputs = (import ./.tack) {
        overrides = args.tackOverrides or { };
        flakeInputs = args;
      };
      inherit (inputs) nixpkgs flake-utils;
      kn = inputs.kranix.lib;
      kraVersion = if (self ? shortRev) then self.shortRev else "dev";
      vendorHash = "sha256-GYCAUM3+j72swkJSihiHDFz8T93OqvxyWvyahetL32U=";
    in
    {
      overlays.default =
        _: prev:
        let
          pkgs = nixpkgs.legacyPackages.${prev.stdenv.hostPlatform.system};
          # Track the newest Go in nixpkgs rather than pinning a version.
          # Bare `buildGoModule`/`pkgs.go` still resolve to the previous
          # release, so the `Latest` attributes must be named explicitly.
          buildGo = pkgs.buildGoLatestModule;
        in
        {
          krapage = buildGo {
            pname = "krapage";
            version = kraVersion;
            src = pkgs.nix-gitignore.gitignoreSource [ ] ./.;

            subPackages = [ "cmd/krapage" ];

            inherit vendorHash;
          };

          # Re-build the Go dev tools against the latest Go so everything
          # agrees on a single Go version. golangci-lint and gopls already
          # track it upstream, so they need no override.
          gofumpt = prev.gofumpt.override { buildGoModule = buildGo; };
          # goimports ships wrapped with a `go` on PATH. That `go` must be at
          # least the go.mod directive, or GOTOOLCHAIN=auto tries to fetch a
          # toolchain from inside the network-less treefmt sandbox.
          gotools = prev.gotools.override {
            buildGoModule = buildGo;
            go = pkgs.go_latest;
          };
        };
    }
    // flake-utils.lib.eachDefaultSystem (
      system:
      let
        pkgs = import nixpkgs {
          overlays = [ self.overlays.default ];
          inherit system;
        };
        common = {
          inherit pkgs;
          root = ./.;
          pname = "krapage";
          version = kraVersion;
          inherit vendorHash;
          goPkg = pkgs.go_latest;
          embedDirs = [ ./data ];
        };
        buildDeps = with pkgs; [
          git
          gnumake
          go_latest
        ];
        devDeps =
          with pkgs;
          buildDeps
          ++ [
            golangci-lint
            entr
          ];
      in
      {
        # `nix develop`
        devShells.default = pkgs.mkShell {
          buildInputs =
            with pkgs;
            [
              (writeShellScriptBin "krarun" ''
                go run ./cmd/krapage --verbose
              '')
              (writeShellScriptBin "kradev" ''
                fd .go | entr -r krarun
              '')

              (writeShellScriptBin "nix-vendor-sri" ''
                set -eu
                OUT=$(mktemp -d -t nar-hash-XXXXXX)
                rm -rf "$OUT"
                go mod vendor -o "$OUT"
                go run tailscale.com/cmd/nardump --sri "$OUT"
                rm -rf "$OUT"
              '')

              (writeShellScriptBin "go-mod-update-all" ''
                cat go.mod | ${pkgs.ripgrep}/bin/rg "\t" | ${pkgs.ripgrep}/bin/rg -v indirect | ${pkgs.gawk}/bin/awk '{print $1}' | ${pkgs.findutils}/bin/xargs go get -u
                go mod tidy
              '')
            ]
            ++ devDeps;
        };

        # `nix build`
        packages = with pkgs; {
          inherit krapage;
          default = kn.goBuild common;
        };

        formatter = kn.formatter common;

        checks = {
          build = kn.goBuild common;
          gotest = kn.goTest common;
          golangci-lint = kn.goLint common;
          formatting = kn.goFormat common;
        };

        # `nix run`
        apps =
          let
            # mkApp drops meta, and `nix flake check` warns on apps without it.
            krapage = flake-utils.lib.mkApp { drv = pkgs.krapage; } // {
              meta.description = "Run the krapage web server";
            };
          in
          {
            inherit krapage;
            default = krapage;
          };
      }
    )
    // {
      nixosModules.default =
        {
          pkgs,
          lib,
          config,
          ...
        }:
        let
          cfg = config.services.krapage;
        in
        {
          options = with lib; {
            services.krapage = {
              enable = mkEnableOption "Enable krapage";

              package = mkOption {
                type = types.package;
                description = ''
                  krapage package to use
                '';
                default = pkgs.krapage;
              };

              user = mkOption {
                type = types.str;
                default = "krapage";
                description = "User account under which krapage runs.";
              };

              group = mkOption {
                type = types.str;
                default = "krapage";
                description = "Group account under which krapage runs.";
              };

              dataDir = mkOption {
                type = types.path;
                default = "/var/lib/krapage";
                description = "Path to data dir";
              };

              tailscaleKeyPath = mkOption {
                type = types.path;
              };

              verbose = mkOption {
                type = types.bool;
                default = false;
              };

              localhostPort = mkOption {
                type = types.port;
                default = 56661;
              };

              environmentFile = mkOption {
                type = types.nullOr types.path;
                default = null;
                example = "/var/lib/secrets/krapageSecrets";
              };
            };
          };
          config = lib.mkIf cfg.enable {
            systemd.services.krapage = {
              enable = true;
              script =
                let
                  args = [
                    "--ts-key-path ${cfg.tailscaleKeyPath}"
                    "--listen-addr localhost:${toString cfg.localhostPort}"
                  ]
                  ++ lib.optionals cfg.verbose [ "--verbose" ];
                in
                ''
                  ${cfg.package}/bin/krapage ${lib.concatStringsSep " " args}
                '';
              wantedBy = [ "multi-user.target" ];
              after = [ "network-online.target" ];
              wants = [ "network-online.target" ];
              serviceConfig = {
                User = cfg.user;
                Group = cfg.group;
                Restart = "always";
                RestartSec = "15";
                WorkingDirectory = cfg.dataDir;
                EnvironmentFile = lib.optional (cfg.environmentFile != null) cfg.environmentFile;
              };
              path = [ cfg.package ];
            };
          };
        };
    };
}
