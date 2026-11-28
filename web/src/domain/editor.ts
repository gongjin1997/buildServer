import type { Field } from './forms'

export const appOwnershipFields = ['project_id', 'name', 'display_name', 'description']
export const appBuildFields = ['repository', 'organization', 'platform', 'default_mode', 'initial_tag', 'tag_template', 'tag_regex', 'version_increment', 'latest_strategy', 'max_layers']

export function appEditorFields(fields: Field[], erp: boolean) {
  return erp ? fields.filter(field => appOwnershipFields.includes(field.key) || appBuildFields.includes(field.key)) : fields
}

// 仅定义编辑分区；字段校验、权限与 API 仍由原页面负责。
const appSections = [
  {title:'基本信息',description:'选择项目并指定镜像的存放位置与部署单元标识。',keys:['name','display_name','origin_du','real_du_name','project_id','repository','organization','description']},
  {title:'构建与制品',description:'基础镜像、目标架构以及文件在镜像中的处理方式。',keys:['base_image','default_mode','platform','target_dir','target_name','chown','extract_zip','push_latest']},
  {title:'版本策略',description:'定义新版本生成规则与累加构建的层数限制。',keys:['initial_tag','tag_regex','tag_template','version_increment','latest_strategy','max_layers']},
  {title:'Dockerfile 模板',description:'模板变量沿用后端构建规则。',keys:['full_template','incremental_template']},
]
export function editorSections(entity:string,fields:Field[]) {
  if(entity !== 'apps') return [{title:'基本信息',description:'',fields}]
  return appSections.map(section=>({...section,fields:fields.filter(f=>section.keys.includes(f.key))})).filter(s=>s.fields.length)
}
