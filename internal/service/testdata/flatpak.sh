set -eu
root=$1
export FLATPAK_USER_DIR=$root/user FLATPAK_SYSTEM_DIR=$root/system HOME=$root/home XDG_RUNTIME_DIR=$root/run
unset XDG_DATA_HOME XDG_CONFIG_HOME XDG_CACHE_HOME
mkdir -p "$HOME" "$XDG_RUNTIME_DIR"
app=org.example.Test
runtime=org.example.Runtime/x86_64/stable
commit=$(printf '%064d' 1)
for ref in app/$app/x86_64/stable runtime/$runtime; do
 dir=$FLATPAK_USER_DIR/$ref
 if [[ $ref == runtime/* ]]; then dir=$FLATPAK_SYSTEM_DIR/$ref; fi
 mkdir -p "$dir/$commit/files/bin"
 ln -s "$commit" "$dir/active"
 touch "$dir/$commit/files/.ref"
 /usr/bin/python3 -c 'from gi.repository import GLib; import sys; open(sys.argv[1],"wb").write(GLib.Variant("(ssasta{sv})",("local",sys.argv[2],[],0,{"deploy-version":GLib.Variant("u",10)})).get_data_as_bytes().get_data())' "$dir/$commit/deploy" "$commit"
done
ln -s x86_64/stable "$FLATPAK_USER_DIR/app/$app/current"
a=$FLATPAK_USER_DIR/app/$app/current/active
r=$FLATPAK_SYSTEM_DIR/runtime/$runtime/active
printf '[Application]\nname=%s\nruntime=%s\ncommand=demo\n' "$app" "$runtime" >$a/metadata
printf '[Runtime]\nname=org.example.Runtime\n' >$r/metadata
cat >$a/files/bin/demo <<'EOF'
#!/bin/sh
test ! -e /dev/input && test ! -e /run/dbus/system_bus_socket && test -z "${DBUS_SESSION_BUS_ADDRESS-}" || exit 8
if [ "$1" = --display ]; then
 test -n "$DISPLAY" && test -S "/tmp/.X11-unix/X${DISPLAY#:}" || exit 10
else
 test -z "${DISPLAY-}" || exit 11
fi
test -n "$XDG_DATA_HOME" || exit 9
printf "data=%s args=%s\n" "$XDG_DATA_HOME" "$*"
echo result >"$XDG_DATA_HOME/result"
EOF
chmod +x $a/files/bin/demo
mkdir -p $r/files/{lib64,etc}
cp -L /bin/sh $r/files/bin/sh
ldd /bin/sh | awk '{for(i=1;i<=NF;i++) if($i ~ /^\//) print $i}' | xargs -I% cp -L % $r/files/lib64/
