import{it,expect}from'vitest';import{formatValue}from'../src/domain/format';
it('区分零值与缺失，并安全显示无效时间',()=>{expect(formatValue('count',0)).toBe('0');expect(formatValue('count',null)).toBe('—');expect(formatValue('created_at','not-a-date')).toBe('—');expect(formatValue('enabled',false)).toBe('否');expect(formatValue('status','unknown')).toBe('结果待核对');});
