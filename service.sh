#!/system/bin/sh
MODDIR=${0%/*}
[ ! -f "$MODDIR/remove" ] && exec /system/bin/sh "$MODDIR/Surfing_service.sh"
