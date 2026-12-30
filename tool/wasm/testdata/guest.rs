// One guest instance lives for one call. The host copies the result before
// closing the instance and reclaiming its linear memory.
thread_local! {
    static RESULT: std::cell::RefCell<Vec<u8>> = const { std::cell::RefCell::new(Vec::new()) };
}

#[no_mangle]
pub extern "C" fn allocate(size: usize) -> *mut u8 {
    vec![0; size].leak().as_mut_ptr()
}

fn respond(value: &impl serde::Serialize) {
    RESULT.with(|r| r.replace(serde_json::to_vec(value).unwrap()));
}

#[no_mangle]
pub extern "C" fn get_result_ptr() -> *const u8 {
    RESULT.with(|r| r.borrow().as_ptr())
}

#[no_mangle]
pub extern "C" fn get_result_len() -> usize {
    RESULT.with(|r| r.borrow().len())
}
