# Sourced by the product builder and the consumer test, in the app directory.
app_tags() {
  case "$1" in
    static) printf '%s\n' px_static,px_make ;;
    dynamic) printf '%s\n' px_make ;;
    *) return 2 ;;
  esac
}

# build_go_app OS ARCH MODE CC NATIVE_DIR OUTPUT
build_go_app() (
  app_tags_value=$(app_tags "$3") || exit 2
  app_cpp="\"-I$5/include\""
  app_ld=-linkmode=external
  case "$1/$3" in
    linux/dynamic) app_ld="$app_ld -extldflags=-Wl,-rpath,\$ORIGIN" ;;
    darwin/dynamic) app_ld="$app_ld -extldflags=-Wl,-rpath,@loader_path" ;;
    windows/dynamic) app_cpp="$app_cpp -DPXLIB_DLL" ;;
  esac
  CGO_ENABLED=1 GOOS="$1" GOARCH="$2" CC="$4" \
    CGO_CPPFLAGS="$app_cpp" CGO_LDFLAGS="\"-L$5/lib\"" \
    go build -mod=readonly -trimpath -tags "$app_tags_value" -ldflags "$app_ld" -o "$6" .
)
