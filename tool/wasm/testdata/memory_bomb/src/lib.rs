use serde::{Deserialize, Serialize};

#[derive(Deserialize)]
struct Input {
    size_mb: usize,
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

        // Attempt to allocate massive amounts of memory
        let size_bytes = input.size_mb * 1024 * 1024;
        let result = match std::panic::catch_unwind(|| {
            let mut memory_hog: Vec<u8> = Vec::with_capacity(size_bytes);
            memory_hog.resize(size_bytes, 0xFF);
            memory_hog.len()
        }) {
            Ok(allocated) => Output {
                result: Some(format!("Allocated {} bytes", allocated)),
                error: None,
            },
            Err(_) => Output {
                result: None,
                error: Some("Memory allocation failed (sandbox limit enforced)".to_string()),
            },
        };

        respond(&result);
    }
}
