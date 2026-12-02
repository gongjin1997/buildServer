<script setup lang="ts">
import { User, Lock, Monitor, Key, Stamp } from "@element-plus/icons-vue";
import SectionNav from "@/components/SectionNav.vue";
import PageHeader from "@/components/PageHeader.vue";
import { computed, onMounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { ElMessage as message } from "element-plus";
import { api } from "@/api/http";
import { useSession } from "@/stores/session";
import { useDraft, confirmAction } from "@/composables/workflow";
import { errorMessage } from "@/domain/format";
import { safeNext } from "@/domain/navigation";
import Fields from "@/components/Fields.vue";
import type { TableHandle } from '@/components/dataTable'
import DataTable from "@/components/DataTable.vue";
import AccessSummaryList from "@/components/AccessSummaryList.vue";
import type { AccessSummary } from "@/api/generated";
interface AccountForm {
  display_name?: string; email?: string; old_password?: string; new_password?: string; confirm_password?: string
  token_name?: string; expires_days?: number; password?: string; confirm?: string
}
interface SessionRow { id: string; current: boolean }
interface TokenRow { id: number }
const route = useRoute(),
  router = useRouter(),
  session = useSession(),
  tab = ref(route.path.endsWith("password") ? "password" : "profile"),
  draft = ref<AccountForm>({ display_name: session.user?.display_name, email: session.user?.email }),
  error = ref(""),
  token = ref(""),
  busy = ref(false),
  profileFields = ref<{ validate(): Promise<boolean> | undefined }>(),
  tokenFields = ref<{ validate(): Promise<boolean> | undefined }>();
const { clean, allowed } = useDraft(draft);
const accountTabs=computed(()=>[
  {key:'profile',title:'个人资料',icon:User},{key:'access',title:'我的权限',icon:Stamp},{key:'password',title:'修改密码',icon:Lock},
  {key:'sessions',title:'登录会话',icon:Monitor},{key:'tokens',title:'API 令牌',icon:Key},
].filter(item=>!session.user?.must_change_password || item.key==='password'))
function resetTabDraft(key: string) {
  if (key === 'profile') draft.value = { display_name: session.user?.display_name, email: session.user?.email };
  else if (key === 'tokens') draft.value = { token_name: '', expires_days: 30 };
  else draft.value = {};
  clean();
}
async function select(key:string){
  if(tab.value===key || busy.value || !await allowed())return
  if(key==='password'){await router.push('/account/password');return}
  if(route.path==='/account/password'){await router.push({path:'/account',query:key==='profile'?{}:{tab:key}});return}
  tab.value=key;token.value='';error.value='';resetTabDraft(key)
  await router.replace({path:'/account',query:key==='profile'?{}:{tab:key}})
}
if(!session.user?.must_change_password && route.path==='/account' && ['tokens','sessions','access'].includes(String(route.query.tab))) {
  tab.value=String(route.query.tab);
  resetTabDraft(tab.value);
}
watch(()=>route.query.tab,(value)=>{if(route.path==='/account' && !session.user?.must_change_password){tab.value=['tokens','sessions','access'].includes(String(value))?String(value):'profile';token.value='';resetTabDraft(tab.value)}})
// What the signed-in account can do, loaded when the tab opens.
const access = ref<AccessSummary>(), accessError = ref(""), accessLoading = ref(false);
async function loadAccess() {
  accessLoading.value = true; accessError.value = "";
  try { access.value = await api.get<AccessSummary>("/api/account/access"); }
  catch (e) { accessError.value = errorMessage(e, "权限加载失败"); }
  finally { accessLoading.value = false; }
}
watch(tab, (value) => { if (value === "access") void loadAccess(); }, { immediate: true });
onMounted(() => clean());
async function refreshAccount() {
  await Promise.all([session.load(), sessionsTable.value?.reload(), tokensTable.value?.reload(), tab.value === "access" ? loadAccess() : undefined]);
}
async function save() {
  if (busy.value) return;
  if (profileFields.value && !(await profileFields.value.validate()?.catch(() => false))) return;
  busy.value = true;
  error.value = "";
  try {
    if (tab.value === "password") {
      if (draft.value.new_password !== draft.value.confirm_password)
        throw new Error("两次新密码不一致");
      await api.put("/api/account/password", {
        old_password: draft.value.old_password,
        new_password: draft.value.new_password,
      });
      draft.value = {};
      clean();
      await session.load();
      await router.replace(safeNext(route.query.next, "/account"));
    } else {
      await api.put("/api/account/profile", {
        display_name: draft.value.display_name,
        email: draft.value.email,
      });
      await session.load();
      clean();
    }
    message.success("已保存");
  } catch (e) {
    error.value = errorMessage(e, "保存失败");
  } finally {
    busy.value = false;
  }
}
async function revoke(path: string, currentSession = false) {
  const title = currentSession ? "撤销当前登录会话？" : "撤销此访问凭据？";
  const tip = currentSession ? "撤销当前会话将立即退出登录，需要重新验证身份。" : "撤销后使用该凭据的访问将立即失效。";
  if (await confirmAction(title, tip)) {
    try {
      await api.del(path);
      if (currentSession) {
        session.clear();
        await router.replace("/login");
        return;
      }
      await sessionsTable.value?.reload(); await tokensTable.value?.reload(); message.success("已撤销");
    } catch (e) {
      error.value = errorMessage(e, "撤销失败");
    }
  }
}
async function copyToken() {
  if (!token.value) return;
  try {
    await navigator.clipboard.writeText(token.value);
    message.success("令牌已复制到剪贴板");
  } catch {
    message.error("无法写入剪贴板，请手动复制");
  }
}
async function createToken() {
  if(busy.value)return
  if (tokenFields.value && !(await tokenFields.value.validate()?.catch(() => false))) return;
  if(!String(draft.value.token_name||'').trim()){error.value='请填写令牌名称';return}
  busy.value=true;error.value=''
  try {
    const result = await api.post<{token: string}>("/api/account/tokens", {
      name: String(draft.value.token_name).trim(),
      expires_days: draft.value.expires_days || 30,
    });
    token.value = result.token;draft.value.token_name="";clean(); await tokensTable.value?.reload();
  } catch (e) {
    error.value = errorMessage(e, "创建令牌失败");
  } finally {busy.value=false}
}
const sessionsTable=ref<TableHandle>(),tokensTable=ref<TableHandle>();
</script>
<template><div class="stack"><PageHeader :title="route.path === '/account/password' ? '修改密码' : '个人账号'" :refresh="refreshAccount"/><el-alert v-if="session.user?.must_change_password" title="请先修改初始密码，再使用其他功能。新密码需包含字母和数字。" type="warning" :closable="false"/><el-alert v-if="error" :title="error" type="error" :closable="false"/>
<div class="settings-layout"><SectionNav label="账号设置" :items="accountTabs" :selected="tab" :disabled="busy" @select="select" /><div class="stack settings-form">
<section v-if="tab==='access'" class="hi-card account-access" aria-label="我的权限" v-loading="accessLoading"><el-alert v-if="accessError" :title="accessError" type="error" :closable="false" show-icon /><AccessSummaryList :summary="access" empty-text="尚未获得任何授权。需要构建或发布权限时，请联系平台管理员。" /><p v-if="access && !access.platform_admin && access.grants.length" class="account-access-note">如需调整权限，请联系平台管理员。</p></section>
<section v-if="tab!=='sessions' && tab!=='access'" class="hi-card" :aria-label="accountTabs.find(t=>t.key===tab)?.title">
<template v-if="tab==='profile'||tab==='password'"><Fields ref="profileFields" layout="rows" v-model="draft" :fields="tab==='profile'?[{key:'display_name',label:'显示名称'},{key:'email',label:'邮箱'}]:[{key:'old_password',label:'原密码',type:'password',required:true},{key:'new_password',label:'新密码',type:'password',required:true},{key:'confirm_password',label:'确认新密码',type:'password',required:true}]" @submit="save"/><div class="form-actions account-actions"><el-button type="primary" :loading="busy" @click="save">{{tab==='password'?'修改密码':'保存资料'}}</el-button></div></template>
<template v-if="tab==='tokens'"><Fields ref="tokenFields" layout="rows" v-model="draft" :fields="[{key:'token_name',label:'令牌名称',required:true},{key:'expires_days',label:'有效天数',type:'number',min:1,max:365}]" @submit="createToken"/><div class="form-actions account-actions"><el-button type="primary" :loading="busy" @click="createToken">创建令牌</el-button></div><el-alert v-if="token" title="仅显示一次，请保存后关闭。" type="warning" :closable="false" class="mt-12"/><pre v-if="token" class="code mt-12">{{token}}</pre><div v-if="token" class="action-group mt-8"><el-button type="primary" plain @click="copyToken">复制令牌</el-button><el-button @click="token=''">清除显示</el-button></div></template>
</section>
<!-- @vue-generic {SessionRow} -->
<DataTable v-if="tab==='sessions'" ref="sessionsTable" title="登录会话" endpoint="/api/account/sessions" :columns="[{field:'created_at',title:'创建时间'},{field:'ip',title:'来源'},{field:'expires_at',title:'到期时间'},{field:'current',title:'当前会话'}]"><template #cell-current="{ value }"><el-tag v-if="value" type="success" size="small">当前会话</el-tag><span v-else class="muted">否</span></template><template #actions="{row}"><el-button link type="danger" @click="revoke(`/api/account/sessions/${row.id}`, !!row.current)">撤销</el-button></template></DataTable>
<!-- @vue-generic {TokenRow} -->
<DataTable v-if="tab==='tokens'" ref="tokensTable" title="已创建的令牌" endpoint="/api/account/tokens" :columns="[{field:'name',title:'名称'},{field:'prefix',title:'前缀'},{field:'expires_at',title:'到期时间'}]"><template #actions="{row}"><el-button link type="danger" @click="revoke(`/api/account/tokens/${row.id}`)">撤销</el-button></template></DataTable>
</div></div></div></template>

<style scoped>
.account-access { display: grid; gap: 14px; align-content: start; }
.account-access > * { max-width: 760px; }
.account-access-note { margin: 0; color: var(--hi-text-3); font-size: var(--hi-type-caption); }
/* Short account forms keep their action under the fields instead of the bottom of the full-height card. */
.settings-form .account-actions.form-actions { margin-top: 0; justify-content: flex-start; width: min(100%, 640px); padding-left: 148px; }
@media (max-width: 767px) {
  .settings-form .account-actions.form-actions { padding-left: 0; }
}
</style>
