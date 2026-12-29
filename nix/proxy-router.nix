{
  lib,
  buildGoModule,
  installShellFiles,
  atlas,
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

  nativeBuildInputs = [ installShellFiles ];
  env.CGO_ENABLED = "1";
  tags = [ "atlas" ];
  ldflags = [
    "-s"
    "-w"
  ];

  # Match build-linux.sh without making Go dependency fetching depend on Atlas.
  postConfigure = ''
    cp ${lib.getExe atlas} internal/cli/atlas-linux.bin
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
