# bash completion for {{name}}

_{{name}}_completion() {
    local cmd=$1 out directives line i

    COMPREPLY=()

    if [[ $cmd == "~/"* ]]; then
        cmd=$HOME/${cmd:2}
    fi

    # "command" skips the functions and aliases, they could change the arguments.
    out=$(command "$cmd" __complete --help=true -- bash "${COMP_LINE:0:COMP_POINT}" "$2" "${COMP_TYPE-}" 2>/dev/null) || return 0

    {
        IFS= read -r directives

        while IFS= read -r line; do
            COMPREPLY+=("$line")
        done
    } <<<"$out"

    directives=" ${directives#:} "

    # Without any candidate, bash completes the files on its own.
    if [[ $directives == *" files "* && ${#COMPREPLY[@]} -eq 0 ]]; then
        return 0
    fi

    if [[ $directives == *" files "* ]]; then
        while IFS= read -r line; do
            COMPREPLY+=("$line")
        done < <(compgen -f -- "$2")
    elif [[ $directives == *" dirs "* ]]; then
        while IFS= read -r line; do
            COMPREPLY+=("$line")
        done < <(compgen -d -- "$2")
    fi

    # The bash shipped with macOS does not have compopt.
    if ! type compopt &>/dev/null; then
        # The files are only quoted by bash with the filenames option.
        if [[ $directives == *" files "* || $directives == *" dirs "* ]]; then
            for i in "${!COMPREPLY[@]}"; do
                printf -v line %q "${COMPREPLY[i]}"
                COMPREPLY[i]=$line
            done
        fi

        return 0
    fi

    compopt +o default +o bashdefault

    if [[ $directives == *" files "* || $directives == *" dirs "* ]]; then
        compopt -o filenames
    fi

    if [[ $directives == *" nospace "* ]]; then
        compopt -o nospace
    fi
}

complete -o bashdefault -o default -F _{{name}}_completion {{name}}
