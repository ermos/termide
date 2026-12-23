[ -f /etc/profile ] && . /etc/profile
for __termide_f in ~/.bash_profile ~/.bash_login ~/.profile; do
  if [ -f "$__termide_f" ]; then . "$__termide_f"; break; fi
done
unset __termide_f
PATH=$TERMIDE_SHIMS:$PATH

# Agents start their commands with a space.
[ -n "$TERMIDE_UNRECORDED" ] && HISTCONTROL=ignorespace${HISTCONTROL:+:$HISTCONTROL}
unset TERMIDE_UNRECORDED

__termide_prompt() {
  local code=$?
  printf '\e]133;D;%s\a\e]7;file://%s%s\a\e]133;A\a' "$code" "$HOSTNAME" "${PWD//%/%25}"
  return $code
}
PROMPT_COMMAND="__termide_prompt${PROMPT_COMMAND:+;$PROMPT_COMMAND}"
