case ":$PATH:" in
    *":$HOME/.pi/agent/bin:"*) ;;
    *) PATH="$HOME/.pi/agent/bin:$PATH"; export PATH ;;
esac
