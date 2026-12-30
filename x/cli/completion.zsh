#compdef {{name}}

# zsh completion for {{name}}

_{{name}}() {
    local out cmd=${(Q)words[1]} ret=1
    local -a lines directives opts

    if [[ $cmd == "~/"* ]]; then
        cmd=$HOME/${cmd#"~/"}
    fi

    # "command" skips the functions and aliases, they could change the arguments.
    out=$(command "$cmd" __complete --help=true -- zsh "${(j: :)words[1,CURRENT-1]} $QIPREFIX$PREFIX" 2>/dev/null) || return 1

    lines=("${(@f)out}")
    directives=(${=lines[1]#:})
    shift lines

    # Only the value of --flag=value is completed.
    if (( ${directives[(Ie)assign]} )); then
        compset -P 1 '*='
    fi

    if (( ${directives[(Ie)nospace]} )); then
        opts=(-S '')
    fi

    if (( $#lines )); then
        _describe -t values value lines "${opts[@]}" && ret=0
    fi

    if (( ${directives[(Ie)files]} )); then
        _files && ret=0
    elif (( ${directives[(Ie)dirs]} )); then
        _files -/ && ret=0
    fi

    return ret
}

# The function is called right away when the script is autoloaded from fpath.
if [[ $funcstack[1] == _{{name}} ]]; then
    _{{name}} "$@"
else
    compdef _{{name}} {{name}}
fi
