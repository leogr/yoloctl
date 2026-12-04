//! Run the selected generation from its first status through its final observation.
use crate::{
    activation_server,
    children::Children,
    entry::{Launch, PROJECTION, Role},
    exit, fs,
    handoff::{SUPERVISOR_OWNER, Shared},
    material::Material,
    monitor::{self, Outcome},
    qualification::Qualified,
    readiness::STARTUP,
    relay, signals,
    status::StatusWriter,
};
use zeroize::Zeroize;

impl Outcome {
    fn failure(error: String) -> Self {
        Self {
            supervisor_first: false,
            main_exit: None,
            diagnostics: vec![error],
        }
    }

    fn record_error<E: std::fmt::Display>(&mut self, result: Result<(), E>) {
        if let Err(e) = result {
            self.diagnostics.push(e.to_string());
        }
    }

    pub fn exit_code(&self) -> u8 {
        self.main_exit
            .as_ref()
            .map_or_else(|| u8::from(!self.diagnostics.is_empty()), |m| m.code())
    }
}

pub fn run(launch: &Launch, release: &Qualified) -> Result<Outcome, String> {
    let cancel = signals::install().map_err(|e| e.to_string())?;
    let mut material = Material::read_pid1(launch, release)?;
    let writer = StatusWriter::for_record(&material.record)?;
    let mut children = Children::default();
    writer
        .publish(STARTUP, &children, None)
        .map_err(|e| e.to_string())?;
    activation_server::await_activation(&material.record, cancel, None)?;
    let shared = Shared::prepare(&material.record)?;
    let prepared = exit::clear_stale(
        &shared.supervisor_run,
        SUPERVISOR_OWNER.0,
        SUPERVISOR_OWNER.1,
    )
    .and_then(|()| fs::directory(PROJECTION, true));
    let mut outcome = match prepared {
        Ok(artifacts) => {
            let started = [Role::Supervisor, Role::Boundary]
                .into_iter()
                .try_for_each(|role| children.start(&material, role, &shared, &artifacts));
            let result = started.and_then(|()| {
                for body in material.files.values_mut() {
                    body.as_mut_slice().zeroize();
                }
                material.files.clear();
                let mut endpoint = relay::Endpoint::new(&shared.supervisor_run, &material.record)?;
                Ok(monitor::run(
                    &shared,
                    cancel,
                    &mut children,
                    &writer,
                    &mut endpoint,
                ))
            });
            let mut outcome = result.unwrap_or_else(Outcome::failure);
            outcome
                .diagnostics
                .extend(children.stop(outcome.supervisor_first));
            outcome.record_error(writer.publish(
                children.final_observation(),
                &children,
                outcome.main_exit.as_ref(),
            ));
            outcome.record_error(fs::close(artifacts));
            outcome
        }
        Err(e) => Outcome::failure(e),
    };
    outcome.record_error(shared.close());
    Ok(outcome)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::exit::MainExit;

    #[test]
    fn process_exit_preserves_the_main_marker_through_cleanup_errors() {
        for failed in [false, true] {
            let mut outcome = Outcome {
                supervisor_first: false,
                main_exit: None,
                diagnostics: Vec::new(),
            };
            if failed {
                outcome.record_error(Err("status write failed"));
            }
            assert_eq!(outcome.exit_code(), u8::from(failed));
            outcome.main_exit = Some(MainExit(None));
            assert_eq!(outcome.exit_code(), 1);
            for code in 0..=u8::MAX {
                outcome.main_exit = Some(MainExit(Some(code)));
                assert_eq!(outcome.exit_code(), code);
            }
        }
    }
}
