{
  lib,
  stdenv,
  buildGoModule,
  installShellFiles,
  atlas ? null,
  swift ? null,
  apple-sdk_15 ? null,
}:
buildGoModule {
  pname = "proxy-router";
  version = "unstable";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../go.mod
      ../go.sum
      ../main.go
      ../internal
    ];
  };
  vendorHash = "sha256-pHI/GdrgcsRaSJx4cWiyXXbvjZqgATTzOHm52tiTamA=";

  nativeBuildInputs = [ installShellFiles ] ++ lib.optionals stdenv.hostPlatform.isDarwin [ swift ];
  buildInputs = lib.optionals stdenv.hostPlatform.isDarwin [ apple-sdk_15 ];
  env =
    {
      CGO_ENABLED = "1";
    }
    // lib.optionalAttrs stdenv.hostPlatform.isDarwin {
      MACOSX_DEPLOYMENT_TARGET = "13.0";
    };
  tags = [ "atlas" ];
  ldflags = [
    "-s"
    "-w"
  ];

  # Match build-linux.sh / build-macos.sh without making Go dependency fetching depend on Atlas.
  postConfigure =
    if stdenv.hostPlatform.isLinux then
      ''
        cp ${lib.getExe atlas} internal/cli/atlas-linux.bin
      ''
    else
      ''
        dir=internal/cli/atlas
        swiftc -swift-version 5 -parse-as-library -O -emit-library -static \
          -target arm64-apple-macosx13.0 -module-name Atlas \
          -sdk "$SDKROOT" \
          -import-objc-header "$dir/Bridge.h" "$dir"/*.swift -o "$dir/libAtlas.a"
        go run ./internal/cli/atlas/stripmodhash "$dir/libAtlas.a"
        swiftlib="${swift}/lib/swift/macosx"
        if [ -d "$swiftlib" ]; then
          export CGO_LDFLAGS="-L$swiftlib ''${CGO_LDFLAGS:-}"
        fi
        if [ -d "$SDKROOT/usr/lib/swift" ]; then
          export CGO_LDFLAGS="-L$SDKROOT/usr/lib/swift ''${CGO_LDFLAGS:-}"
        fi
      '';
  preCheck = ''
    export HOME="$TMPDIR"
  '';
  checkFlags = [ "-trimpath" ];

  postInstall = ''
    # The macOS build helper is tested with the rest of the Go tree.
    rm -f "$out/bin/stripmodhash"
    installShellCompletion --cmd proxy-router \
      --bash <($out/bin/proxy-router completion bash) \
      --fish <($out/bin/proxy-router completion fish) \
      --zsh <($out/bin/proxy-router completion zsh)
  '';
  meta.mainProgram = "proxy-router";
}
