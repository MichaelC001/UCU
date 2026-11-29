# Sourced by scripts: sets UCU's identity (UCU_BUNDLE_ID, UCU_TEAM_ID, ...) from
# internal/identity/identity.env.
eval "$(sed -n 's/^\(UCU_[A-Z_]*\)[[:space:]]*=[[:space:]]*\(.*\)$/\1='\''\2'\''/p' "$(dirname "$0")/../internal/identity/identity.env")"
