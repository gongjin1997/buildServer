import type { Row } from '@/api/types'
export interface Field { key:string; label:string; type?:'text'|'number'|'boolean'|'select'|'password'|'textarea'; required?:boolean; options?:{label:string;value:any}[];help?:string;wide?:boolean;multiple?:boolean;allowCreate?:boolean;disabled?:boolean;min?:number;max?:number;placeholder?:string }
export function validateFields(fields: Field[], value: Row) {
  for(const f of fields) {
    const v=value[f.key]
    if(f.required && (v===undefined||v===null||v===''||Array.isArray(v)&&!v.length)) return `请填写${f.label}`
    if(f.type==='number'&&v!=null&&v!==''&&(!Number.isFinite(Number(v))||(f.min!==undefined&&Number(v)<f.min)||(f.max!==undefined&&Number(v)>f.max))) return `${f.label}超出允许范围`
  }
  return ''
}
export function clone<T>(value:T):T { return JSON.parse(JSON.stringify(value)) }
