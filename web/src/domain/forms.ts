/** A value a generic form field can hold. */
export type FieldValue = string | number | boolean | null | undefined | Array<string | number>
/** The model of a generic <Fields> form: values keyed by field key. */
export type FormValues = Record<string, unknown>
/** A catalog record being edited in <EntityRecordFields> (projects also carry their registry grants). */
export type EntityDraft = FormValues & { registry_orgs?: import('@/api/models').ProjectRegistryOrg[] }
export interface FieldOption { label: string; value: string | number | boolean }
export interface Field { key:string; label:string; type?:'text'|'number'|'boolean'|'select'|'password'|'textarea'; required?:boolean; options?:FieldOption[];help?:string;wide?:boolean;multiple?:boolean;allowCreate?:boolean;disabled?:boolean;min?:number;max?:number;placeholder?:string }
export function validateFields(fields: Field[], value: FormValues) {
  for(const f of fields) {
    const v=value[f.key]
    if(f.required && (v===undefined||v===null||v===''||Array.isArray(v)&&!v.length)) return `请填写${f.label}`
    if(f.type==='number'&&v!=null&&v!==''&&(!Number.isFinite(Number(v))||(f.min!==undefined&&Number(v)<f.min)||(f.max!==undefined&&Number(v)>f.max))) return `${f.label}超出允许范围`
  }
  return ''
}
export function clone<T>(value:T):T { return JSON.parse(JSON.stringify(value)) }
