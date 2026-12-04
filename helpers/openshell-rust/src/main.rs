use std::io::{self, Write};
use std::process::ExitCode;
use yoloctl_openshell_helper::{entry, helper_producer, runtime};

fn main() -> ExitCode {
    // Dispatch before opening any descriptors. Private roles consume the
    // inherited handoff and replace this process; only PID 1 reaches run().
    let result = unsafe { entry::enter(helper_producer!()) }
        .and_then(|(launch, release)| runtime::run(&launch, &release));
    match result {
        Ok(outcome) => {
            for diagnostic in &outcome.diagnostics {
                let _ = writeln!(io::stderr().lock(), "OpenShell helper: {diagnostic}");
            }
            ExitCode::from(outcome.exit_code())
        }
        Err(e) => {
            let _ = writeln!(io::stderr().lock(), "OpenShell helper: {e}");
            ExitCode::FAILURE
        }
    }
}
