# /etc/zshrc derives HISTFILE from ZDOTDIR, which still points at Termide here.
[[ $HISTFILE == $ZDOTDIR/* ]] && HISTFILE=$TERMIDE_USER_ZDOTDIR/.zsh_history
ZDOTDIR=$TERMIDE_USER_ZDOTDIR
[[ -f $ZDOTDIR/.zshrc ]] && source "$ZDOTDIR/.zshrc"
[[ $ZDOTDIR == $HOME ]] && unset ZDOTDIR
unset TERMIDE_USER_ZDOTDIR

# Agents start their commands with a space.
[[ -n $TERMIDE_UNRECORDED ]] && setopt hist_ignore_space
unset TERMIDE_UNRECORDED

path=("$TERMIDE_SHIMS" ${path:#$TERMIDE_SHIMS})

__termide_cwd() { printf '\e]7;file://%s%s\a' "$HOST" "${PWD//\%/%25}" }
__termide_precmd() {
  local code=$?
  if [[ -n $__termide_running ]]; then
    printf '\e]133;D;%s\a' $code
    __termide_running=
  fi
  __termide_cwd
  printf '\e]133;A\a'
}
__termide_preexec() {
  __termide_running=1
  local cmd=${1//\\/\\x5c}
  cmd=${cmd//;/\\x3b}
  printf '\e]633;E;%s\a\e]133;C\a' "${cmd//$'\n'/\\x0a}"
}
precmd_functions=(__termide_precmd $precmd_functions)
preexec_functions+=(__termide_preexec)
chpwd_functions+=(__termide_cwd)
