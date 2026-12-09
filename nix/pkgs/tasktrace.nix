{
  lib,
  python3,
  writeShellApplication,
  symlinkJoin,
}:

let
  src = ../../tasktrace;

  cli = writeShellApplication {
    name = "tasktrace";
    runtimeInputs = [ python3 ];
    text = ''
      export PYTHONPATH="${src}/src"
      exec ${python3}/bin/python3 -m tasktrace "$@"
    '';
  };

  hook = writeShellApplication {
    name = "tasktrace-hook";
    runtimeInputs = [ python3 ];
    text = ''
      export PYTHONPATH="${src}/src"
      # A bare `tasktrace-hook` means the focus entry point, as the dev shim did.
      if [ "$#" -eq 0 ]; then
        set -- focus
      fi
      exec ${python3}/bin/python3 -m tasktrace hook "$@"
    '';
  };
in
symlinkJoin {
  name = "tasktrace-0.1.0";
  paths = [
    cli
    hook
  ];

  meta = {
    description = "Collect attention spans and stitch them into task traces";
    mainProgram = "tasktrace";
    license = lib.licenses.mit;
  };
}
