fn main() {
    if let Err(err) = screeno_agent::run() {
        eprintln!("screeno-agent: {err}");
        std::process::exit(1);
    }
}
