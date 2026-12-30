use serde::{Deserialize, Serialize};

#[derive(Deserialize)]
struct Input {
    a: f64,
    b: f64,
    operation: String,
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

        // Perform simple mathematical operations
        let result = match input.operation.as_str() {
            "add" => input.a + input.b,
            "subtract" => input.a - input.b,
            "multiply" => input.a * input.b,
            "divide" => {
                if input.b == 0.0 {
                    let error_output = Output {
                        result: None,
                        error: Some("division by zero".to_string()),
                    };
                    respond(&error_output);
                    return;
                }
                input.a / input.b
            }
            "power" => input.a.powf(input.b),
            "modulo" => input.a % input.b,
            _ => {
                let error_output = Output {
                    result: None,
                    error: Some(format!("unknown operation: {}", input.operation)),
                };
                respond(&error_output);
                return;
            }
        };

        let output = Output {
            result: Some(result),
            error: None,
        };

        respond(&output);
    }
}
