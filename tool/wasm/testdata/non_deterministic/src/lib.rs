use serde::{Deserialize, Serialize};

#[derive(Deserialize)]
struct Input {
    expression: String,
}

#[derive(Serialize)]
struct Output {
    #[serde(skip_serializing_if = "Option::is_none")]
    result: Option<f64>,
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

        // A reused instance would return a different result on each call.
        thread_local! {
            static CALLS: std::cell::Cell<u64> = const { std::cell::Cell::new(0) };
        }
        let count = CALLS.with(|calls| {
            calls.set(calls.get() + 1);
            calls.get()
        });

        // Return different results based on state
        let result_value = if input.expression == "2 + 2" {
            4.0 + (count as f64)
        } else {
            count as f64
        };

        let output = Output {
            result: Some(result_value),
            error: None,
        };

        respond(&output);
    }
}
