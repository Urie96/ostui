let
  nixpkgs = fetchTarball "https://github.com/NixOS/nixpkgs/archive/fd487183437963a59ba763c0cc4f27e3447dd6dd.tar.gz";

  goVersion = 24; # Change this to update the whole stack

  pkgs = import nixpkgs {
    config = { };
    overlays = [
      (final: prev: {
        go = final."go_1_${toString goVersion}";
      })
    ];
  };
in
pkgs.mkShell {
  buildInputs = [
    pkgs.mpv # 提供 mpv/client.h
    pkgs.pkg-config # 如果需要 pkg-config 检测 mpv
  ];
  packages = with pkgs; [
    go
    # gotools
    # golangci-lint
  ];
}
