// 从 Go 生成的 OpenAPI 创建 TS 数据契约，避免维护第二份字段定义。
import {readFile,writeFile} from 'node:fs/promises';
const root=new URL('../',import.meta.url);const spec=JSON.parse(await readFile(new URL('api/openapi.json',root),'utf8'));
function type(s){if(s.$ref)return s.$ref.split('/').at(-1)+(s.nullable?' | null':'');if(!s.type)return 'unknown';if(s.enum)return s.enum.map(v=>JSON.stringify(v)).join(' | ')+(s.nullable?' | null':'');let t=s.type==='array'?`Array<${type(s.items)}>`:s.type==='object'&&s.additionalProperties?`Record<string, ${type(s.additionalProperties)}>`:s.type==='object'?`{ ${Object.entries(s.properties||{}).map(([k,v])=>`${JSON.stringify(k)}${s.required?.includes(k)?'':'?'}: ${type(v)}`).join('; ')} }`:s.type==='integer'||s.type==='number'?'number':s.type==='boolean'?'boolean':'string';return t+(s.nullable?' | null':'');}
const text='// 此文件由 scripts/generate-contracts.mjs 生成，请修改 Go contracts 后重建。\n'+Object.entries(spec.components.schemas).map(([name,s])=>`export type ${name} = ${type(s)};`).join('\n')+'\n';
const tiers=JSON.stringify(spec['x-environment-tiers']);
const output=text+'export const environmentTiers = '+tiers+' as const;\n';const target=new URL('web/src/api/generated.ts',root);
// --check 只比对不写入：契约与 Go 定义不一致时以 1 退出（OLD-OPS-20）。
if(process.argv.includes('--check')){const current=await readFile(target,'utf8').catch(()=> '');if(current!==output){console.error('web/src/api/generated.ts 与 api/openapi.json 不一致，请执行 make contract');process.exit(1);}}else{await writeFile(target,output);}
