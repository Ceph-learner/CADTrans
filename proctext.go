package main

// decodeUTF16 把 UTF-16 码元序列解成 Go 字符串（含代理对处理）。
//
// 纯逻辑、无平台依赖：Windows 的 decodeProcOutput 用它解 powershell 的
// UTF-16LE 输出，非 Windows 的桩同样需要，故放在无 build tag 的通用文件里，
// 避免两边各写一份或交叉编译缺失。
func decodeUTF16(u []uint16) string {
	rs := make([]rune, 0, len(u))
	for i := 0; i < len(u); i++ {
		c := u[i]
		if c >= 0xD800 && c <= 0xDBFF && i+1 < len(u) {
			if c2 := u[i+1]; c2 >= 0xDC00 && c2 <= 0xDFFF {
				rs = append(rs, rune(c-0xD800)<<10|rune(c2-0xDC00)+0x10000)
				i++
				continue
			}
		}
		rs = append(rs, rune(c))
	}
	return string(rs)
}
