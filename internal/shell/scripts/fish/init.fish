set -gx PATH $TERMIDE_SHIMS (string match -v -- $TERMIDE_SHIMS $PATH)
function __termide_prompt --on-event fish_prompt
    printf '\e]7;file://%s%s\a\e]133;A\a' $hostname (string replace -a '%' '%25' -- $PWD)
end
