use serde::{Deserialize, Serialize};

#[derive(Deserialize)]
struct Input {
    iterations: u64,
}

#[derive(Serialize)]
struct Output {
    #[serde(skip_serializing_if = "Option::is_none")]
    result: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    error: Option<String>,
}

include!("../../guest.rs");

#[no_mangle]
pub extern "C" fn execute(input_ptr: *const u8, input_len: usize) {
    unsafe {
        let input_slice = std::slice::from_raw_parts(input_ptr, input_len);
        let input_str = match std::str::from_utf8(input_slice) {
            Ok(s) => s,
            Err(e) => {
                let error_output = Output {
                    result: None,
                    error: Some(format!("invalid UTF-8: {}", e)),
                };
                respond(&error_output);
                return;
            }
        };

        let input: Input = match serde_json::from_str(input_str) {
            Ok(i) => i,
            Err(e) => {
                let error_output = Output {
                    result: None,
                    error: Some(format!("invalid JSON: {}", e)),
                };
                respond(&error_output);
                return;
            }
        };

        // A short call must complete. Long calls must be interrupted by the host.
        let mut counter = 0u64;
        while counter < input.iterations {
            counter = std::hint::black_box(counter + 1);
        }

        let output = Output {
            result: Some(format!("Completed {} iterations", counter)),
            error: None,
        };

        respond(&output);
    }
}
