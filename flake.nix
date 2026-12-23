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
    { ... }@args:
    let
      inputs = (import ./.tack) {
        overrides = args.tackOverrides or { };
        flakeInputs = args;
      };
      inherit (inputs) nixpkgs flake-utils;
      kn = inputs.kranix.lib;
      callApp = pkgs: kn.callGoApp pkgs inputs.go ./package.nix { };
      common = pkgs: {
        inherit pkgs;
        root = ./.;
        pname = "krapage";
        inherit (callApp pkgs) vendorHash;
        goSource = inputs.go;
        embedDirs = [
          ./data
          ./htmxjs
          ./htmxsse
        ];
        package = callApp pkgs;
      };
    in
    {
      overlays.default = final: _: { krapage = callApp final; };
    }
    // flake-utils.lib.eachSystem [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ] (
      system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
        c = common pkgs;
        krapage = c.package;
        promrules = {
          inherit pkgs;
          root = ./promrules;
          pname = "promrules";
          vendorHash = "sha256-vjGhS7nhjXlms1ZsRG6Qy/7ategUIgwiBwk943cz9Lk=";
          goSource = inputs.go;
        };
        inherit (kn.goDevTools c) go golangci-lint;
        buildDeps = with pkgs; [
          git
          gnumake
          go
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
        packages = {
          inherit krapage;
          default = krapage;
        };

        formatter = kn.formatter c;

        checks = {
          build = krapage;
          gotest-race = kn.goTest (
            c
            // {
              goRace = true;
              testFlags = [ "-shuffle=on" ];
            }
          );
          golangci-lint = kn.goLint c;
          formatting = kn.goFormat c;
          # promrules is its own module (only a YAML dependency), so the
          # root module's checks do not reach it.
          promrules-gotest = kn.goTest promrules;
          promrules-golangci-lint = kn.goLint promrules;
        };

        # `nix run`
        apps =
          let
            # mkApp drops meta, and `nix flake check` warns on apps without it.
            app = flake-utils.lib.mkApp { drv = krapage; } // {
              meta.description = "Run the krapage web server";
            };
          in
          {
            krapage = app;
            default = app;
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
                default = callApp pkgs;
                defaultText = lib.literalExpression "krapage built with kra's pinned Go on the host's pkgs";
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

              listenHost = mkOption {
                type = types.str;
                default = "localhost";
                description = "Address the public site listens on, for a reverse proxy on another host.";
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
                    "--listen-addr ${cfg.listenHost}:${toString cfg.localhostPort}"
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
