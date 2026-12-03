// 此文件由 scripts/generate-contracts.mjs 生成，请修改 Go contracts 后重建。
export type AccessGrant = { "capabilities": Array<string>; "cluster_name"?: string; "effective": boolean; "environment_name"?: string; "expires_at": string | null; "expiring": boolean; "id": number; "limits_text"?: string; "namespace_count": number; "production": boolean; "production_blocked": Array<string>; "production_only": boolean; "reason"?: string; "role": string; "role_name": string; "scope_id": number; "scope_name": string; "scope_type": string };
export type AccessSummary = { "enabled": boolean; "grants": Array<AccessGrant>; "platform_admin": boolean };
export type AccountCreate = { "display_name"?: string; "email"?: string; "enabled"?: boolean; "password"?: string; "platform_admin"?: boolean; "username": string };
export type AccountImportPreview = { "can_apply": boolean; "default_password": AccountPasswordStatus; "rows": Array<AccountImportRow>; "token": string };
export type AccountImportResult = { "accounts": Array<ImportedAccount>; "created": number; "import_id": number };
export type AccountImportRow = { "display_name": string; "email": string; "enabled": boolean; "errors": Array<string>; "row": number; "username": string };
export type AccountListItem = { "created_at": string; "display_name": string; "email": string; "enabled": boolean; "grant_count": number; "id": number; "last_login_at": string | null; "must_change_password": boolean; "password_changed_at": string | null; "platform_admin": boolean; "roles": Array<string>; "session_count": number; "updated_at": string; "username": string };
export type AccountPage = { "items": Array<AccountListItem>; "summary": AccountSummary; "total": number };
export type AccountPasswordReset = { "mode"?: "generate" | "default" | "manual"; "password"?: string };
export type AccountPasswordResetResult = { "mode": "generate" | "default" | "manual"; "password"?: string };
export type AccountPasswordStatus = { "initial_password_set": boolean; "initial_password_usable": boolean; "password_min_length": number };
export type AccountRecord = { "display_name": string; "email": string; "enabled": boolean; "id": number; "must_change_password": boolean; "username": string };
export type AccountSummary = { "admins": number; "disabled": number; "enabled": number; "password_pending": number; "total": number };
export type AppBindingPreview = { "bindings"?: Array<UnitBinding>; "missing"?: Array<string>; "name": string; "objects"?: Array<Record<string, unknown>>; "preview_token": string; "ready": boolean; "workload_kind": string };
export type AppBindingWrite = { "app_id": number; "bindings"?: Array<UnitBinding>; "name"?: string; "namespace_id": number; "preview_token"?: string; "project_id": number; "workload_kind"?: string };
export type AppTemplateWrite = { "base_version": number; "certificate_refs": Array<UnitCertificate>; "config_artifact_version_id"?: number | null; "required_params": Array<string>; "required_resources": Array<string>; "secret_refs": Array<string>; "workload_kind": string; "workload_template_version_id"?: number | null };
export type ApprovalDecisionResult = { "ok": boolean };
export type ApprovalRecord = { "comment": string; "decision": string; "display_name": string; "id": number };
export type ArtifactDraftPublish = { "base_version": number; "template_version": number; "version"?: string };
export type ArtifactDraftRevision = { "base_version": number; "template_version": number };
export type ArtifactEditor = { "can_reveal": boolean; "files": Record<string, ArtifactEditorFile>; "origin": string; "template_version": number; "version": number };
export type ArtifactEditorFile = { "bytes": number; "count": number; "protected": boolean; "text"?: string | null };
export type ArtifactEditorWrite = { "base_version": number; "files": Record<string, string | null>; "template_version": number };
export type ArtifactManifest = { "files": Record<string, string>; "global_count": number; "global_version": string; "ordinary_refs": Array<string>; "secret_count": number; "secret_version": string; "sensitive_refs": Array<string> };
export type ArtifactSelection = { "app_artifact"?: ConfigArtifactInfo | null; "app_id": number; "artifact"?: ConfigArtifactInfo | null; "base_version": number; "can_edit": boolean; "config_artifact_version_id": number | null; "history": Array<ConfigArtifactInfo>; "mode": string; "runtime_sources": Record<string, string> };
export type ArtifactSelectionWrite = { "base_version": number; "config_artifact_version_id"?: number | null; "mode"?: string; "runtime_sources"?: Record<string, string> };
export type BindingBatch = { "action": string; "days"?: number; "expires_at"?: string | null; "ids": Array<number> };
export type BindingBatchResult = { "skipped": Array<BindingBatchSkipped>; "updated": number };
export type BindingBatchSkipped = { "id": number; "reason": string };
export type BindingChange = { "field": string; "from": string | null; "to": string | null };
export type BindingCheckWrite = { "version": number };
export type BindingCreated = { "created": number; "id": number; "ids": Array<number>; "preview"?: boolean; "skipped": Array<BindingSkipped> };
export type BindingGrant = { "limits"?: GrantLimits | null; "role": string; "scope_id"?: number; "scope_ids"?: Array<number>; "scope_type": string };
export type BindingSkipped = { "role": string; "role_name": string; "scope_id": number; "scope_name": string; "scope_type": string; "subject_id": number; "username": string };
export type BindingUpdate = { "expires_at"?: string | null; "limits"?: GrantLimits | null; "note"?: string | null; "preview"?: boolean; "role"?: string | null; "scope_id"?: number | null; "scope_type"?: string | null };
export type BindingUpdated = { "changes": Array<BindingChange>; "id": number; "preview"?: boolean; "replaced_id"?: number };
export type BindingWrite = { "expires_at"?: string; "grants"?: Array<BindingGrant>; "limits"?: GrantLimits | null; "note"?: string; "preview"?: boolean; "role"?: string; "scope_id"?: number; "scope_ids"?: Array<number>; "scope_type"?: string; "subject_id"?: number; "subject_ids"?: Array<number> };
export type BuildApplication = { "build_config_version": string; "build_profile": string; "id": number; "name": string; "project_id": number; "repository"?: string };
export type BuildArtifact = { "digest"?: string; "name": string; "size": number };
export type BuildBaseline = { "id"?: number | null; "tag": string };
export type BuildEnvironment = { "code"?: string; "erp_base_image"?: string; "id": number; "name": string; "tier": string; "version"?: number };
export type BuildJob = { "app_id": number | null; "app_name": string | null; "base_image": string | null; "base_job_id": number | null; "base_registry_id": number | null; "base_registry_name": string | null; "base_registry_version": number | null; "base_tag": string | null; "build_profile": string; "can_cancel"?: boolean | null; "can_reconcile"?: boolean | null; "cancel_requested": boolean; "created_at": string; "created_by": number | null; "destination_repo": string | null; "digest": string | null; "dockerfile": string | null; "environment_id": number | null; "environment_name": string | null; "environment_version": number | null; "error": string | null; "files": Array<BuildArtifact>; "finished_at": string | null; "id": number; "image": string | null; "mode": string | null; "new_tag": string | null; "notes": Array<string>; "operator": string | null; "platform": string | null; "prev_tag": string | null; "project_id": number; "project_name"?: string | null; "registry_id": number | null; "registry_name": string | null; "registry_version": number | null; "remark": string | null; "repository": string | null; "requested_base_tag": string | null; "requested_mode": string | null; "requested_tag": string | null; "root_base_digest": string | null; "root_base_image": string | null; "started_at": string | null; "status": string; "step": string | null };
export type BuildMigrationAfter = { "base_image_source": string; "build_profile": string; "platform": string; "target_path": string };
export type BuildMigrationBefore = { "base_image"?: string; "extract_zip"?: boolean; "platform"?: string; "push_latest"?: boolean; "target_dir"?: string; "target_name"?: string };
export type BuildMigrationPreview = { "after": BuildMigrationAfter; "before": BuildMigrationBefore; "checksum": string };
export type BuildMigrationWrite = { "checksum": string };
export type BuildOrganizationProbe = { "latest"?: string; "message"?: string; "organization": string; "status": string };
export type BuildPlan = { "artifact"?: BuildArtifact | null; "base_candidates"?: Array<BuildBaseline>; "base_image": string; "base_job_id"?: number; "base_registry_id"?: number; "base_registry_name"?: string; "base_registry_version"?: number; "base_tag": string; "build_profile"?: string; "dockerfile"?: string; "environment_id"?: number; "environment_name"?: string; "environment_version"?: number; "image": string; "image_repo": string; "latest": string; "mode": string; "new_tag": string; "notes": Array<string>; "organization": string; "platform": string | null; "preview_token"?: string; "registry_id": number; "registry_name": string; "registry_version": number; "repo_path": string; "requested_mode": string; "root_base_digest"?: string; "root_base_image"?: string; "root_connection"?: BuildRegistryConnection | null; "root_registry_id"?: number; "root_registry_version"?: number; "target_path"?: string };
export type BuildRegistryConnection = { "current_endpoint"?: string; "current_version"?: number | null; "endpoint": string; "id": number; "name": string; "selection": string; "version": number };
export type BuildSelection = { "artifact"?: BuildArtifact | null; "base_tag"?: string; "environment_id"?: number | null; "mode"?: string; "organization"?: string; "registry_id"?: number | null; "registry_version"?: number | null; "tag"?: string };
export type BuildTarget = { "current_endpoint"?: string; "current_version"?: number | null; "default"?: boolean; "endpoint"?: string; "id": number; "name": string; "organization": string; "root_connection"?: BuildRegistryConnection | null; "root_error"?: string; "server"?: string; "tiers"?: Array<string>; "timeout"?: number | null; "version": number };
export type BuildTargets = { "environment"?: BuildEnvironment | null; "environments"?: Array<BuildEnvironment>; "items": Array<BuildTarget> };
export type BuildVersionCatalog = { "base_candidates"?: Array<BuildBaseline>; "default_organization"?: string; "image_repo": string; "latest"?: string; "new_tag"?: string; "organization"?: string; "organization_source"?: string; "preview_required"?: boolean; "registry_id"?: number; "registry_version"?: number; "root_connection"?: BuildRegistryConnection | null; "root_error"?: string; "searched_organizations"?: Array<BuildOrganizationProbe>; "stale"?: boolean; "suggestion_error"?: string; "tags": Array<string>; "warning"?: string };
export type BuildVersions = { "image_repo"?: string; "items": Array<BuildBaseline>; "latest"?: string; "latest_info"?: Record<string, unknown>; "max_layers"?: number | null; "next_tag"?: string; "root_connection"?: BuildRegistryConnection | null; "root_error"?: string; "tags": Array<string>; "total": number; "warning"?: string };
export type CCEBaselineAction = { "action": string; "key": string; "name": string; "reason": string; "type": string };
export type CCEBaselineConfirmation = { "cluster_id"?: number; "display_names"?: string; "preview_token": string; "project_names"?: Record<string, string>; "repository_aliases"?: Record<string, string>; "snapshot": Record<string, unknown> };
export type CCEBaselineInput = { "cluster_id"?: number; "display_names"?: string; "project_names"?: Record<string, string>; "repository_aliases"?: Record<string, string>; "snapshot": Record<string, unknown> };
export type CCEBaselinePreview = { "actions": Array<CCEBaselineAction>; "already_applied": boolean; "counts": Record<string, number>; "plan": Record<string, unknown>; "preview_token": string };
export type CCEBaselineRecord = { "created_at": string; "id": number; "plan": Record<string, unknown>; "result": CCEBaselineResult; "source_digest": string };
export type CCEBaselineResult = { "already_applied": boolean; "counts": Record<string, number>; "id": number; "ids"?: Record<string, unknown> };
export type CCEBaselineView = { "baseline": CCEBaselineRecord | null };
export type CCECluster = { "id": string; "name": string; "phase"?: string; "version"?: string };
export type CCEDiscoverWrite = { "base_version"?: number | null; "cce_ak"?: string; "cce_auth_algorithm"?: string; "cce_domain_id"?: string; "cce_endpoint"?: string; "cce_endpoint_ca"?: string | null; "cce_project_id"?: string; "cce_region"?: string; "cce_sk"?: string; "connection_id"?: number | null; "insecure_skip_tls_verify"?: boolean | null };
export type CCEDiscovery = { "items": Array<CCECluster> };
export type CatalogBinding = { "field"?: string; "id": number; "type": string };
export type CatalogPage = { "catalog_version": number; "items": Array<Record<string, unknown>>; "total": number };
export type CatalogWrite = { "app_id"?: number; "base_version": number; "bindings"?: Array<CatalogBinding>; "description"?: string; "enabled": boolean; "key"?: string; "secret"?: boolean; "value"?: string | null };
export type CertificateMetadataBatch = { "description"?: string | null; "group"?: string | null; "items": Array<CertificateMetadataItem> };
export type CertificateMetadataItem = { "id": number; "metadata_version": number };
export type ClusterCapability = { "message"?: string; "resource": string; "status": string; "verb": string };
export type ClusterCheck = { "capabilities"?: Array<ClusterCapability>; "message": string; "stage": string; "status": string };
export type ClusterTestResult = { "checks"?: Array<ClusterCheck>; "message": string; "ok": boolean; "status": string };
export type ClusterTestWrite = { "namespace"?: string };
export type ClusterWrite = { "access_mode"?: string; "base_version"?: number | null; "cce_ak"?: string; "cce_auth_algorithm"?: string; "cce_cluster_id"?: string; "cce_domain_id"?: string; "cce_endpoint"?: string; "cce_endpoint_ca"?: string | null; "cce_project_id"?: string; "cce_region"?: string; "cce_sk"?: string; "cert_duration_days"?: number | null; "enabled"?: boolean | null; "insecure_skip_tls_verify"?: boolean | null; "kubeconfig"?: string; "name"?: string; "provider"?: string; "tiers"?: Array<string> };
export type CommonRenderKey = { "category": string; "default_value": string | null; "field_id": number | null; "inherited": boolean; "key_name": string; "label": string; "level"?: string; "output_file": string; "overrides"?: Array<CommonRenderOverride>; "preset_value": string | null; "sensitive"?: boolean; "target_path": string; "value_type": string; "version": number };
export type CommonRenderKeyPage = { "items": Array<CommonRenderKey>; "total": number };
export type CommonRenderKeySaved = { "key": string };
export type CommonRenderKeyWrite = { "base_version": number; "value": string };
export type CommonRenderOverride = { "environment_id": number; "environment_name": string; "value": string | null };
export type ConfigArtifactInfo = { "app_id": number; "created_at": string; "created_by": number; "current"?: boolean; "digest": string; "id": number; "manifest": ArtifactManifest; "service_id"?: number | null; "version": string };
export type ConfigArtifactPage = { "items": Array<ConfigArtifactInfo>; "total": number };
export type ConfigBatchWrite = { "preview_tokens": Record<string, string>; "remark"?: string; "service_ids": Array<number> };
export type ConfigCopyConfirmation = { "keys"?: Array<string>; "mode"?: string; "preview_token": string; "source_environment_id": number; "view"?: string };
export type ConfigCopyEnvironment = { "code": string; "id": number; "name": string; "tier": string };
export type ConfigCopyItem = { "action": string; "after": string; "before": string; "category": string; "enabled": boolean; "key": string; "kind": string; "locked": boolean; "reason": string; "secret": boolean };
export type ConfigCopyPreview = { "counts": Record<string, number>; "items": Array<ConfigCopyItem>; "mode": string; "preview_token": string; "source_environment": ConfigCopyEnvironment; "target_environment": ConfigCopyEnvironment; "view": string };
export type ConfigCopyRequest = { "mode"?: string; "source_environment_id": number; "view"?: string };
export type ConfigCopyResult = { "applied": number; "keys": Array<string> };
export type ConfigEntry = { "certificate_id"?: number | null; "certificate_version"?: number | null; "description"?: string; "encoding"?: string; "format"?: string; "keep"?: boolean; "key": string; "placeholder"?: boolean; "value"?: string | null };
export type ConfigImportPreview = { "can_apply": boolean; "counts": Record<string, number>; "rows": Array<ConfigImportRow>; "token": string };
export type ConfigImportResult = { "applied": number };
export type ConfigImportRow = { "action": string; "after"?: string; "before"?: string; "key": string; "message"?: string; "row": number; "secret"?: boolean };
export type ConfigSet = { "entries": Array<ConfigEntry>; "id": number; "kind": string; "level": string; "name": string; "scope_id": number; "scope_type": string; "version": number };
export type ConfigWorkbook = { "content_base64": string; "filename": string };
export type ConfigWrite = { "base_version"?: number; "description"?: string; "entries": Array<ConfigEntry>; "kind": string; "level": string; "name": string; "scope_id": number; "scope_type": string };
export type Connection = { "access_mode"?: string; "auth_server"?: string; "auth_type"?: string | null; "ca_pem_set"?: boolean; "can_manage"?: boolean | null; "cce_auth_algorithm"?: string; "cce_cluster_id"?: string | null; "cce_cluster_name"?: string | null; "cce_credentials_set"?: boolean; "cce_domain_id"?: string; "cce_endpoint"?: string | null; "cce_endpoint_ca_set"?: boolean; "cce_project_id"?: string | null; "cce_region"?: string; "cert_duration_days"?: number | null; "credential_expires_at"?: string | null; "enabled": boolean; "endpoint"?: string; "id": number; "insecure"?: boolean; "insecure_skip_tls_verify"?: boolean | null; "last_test_at": string | null; "last_test_message": string; "name": string; "organization"?: string; "password_set"?: boolean; "preset_key"?: string; "provider"?: string; "pull_password_set"?: boolean; "pull_username"?: string; "pull_username_masked"?: boolean; "server": string | null; "status": string; "tiers": Array<string>; "timeout"?: number; "username"?: string; "username_masked"?: boolean; "version": number };
export type ConnectionPage = { "items": Array<Connection>; "total": number };
export type DeploymentResolve = { "comment": string };
export type DeploymentResume = { "id": number; "status": string };
export type ERPAppCreate = { "default_mode"?: string; "description"?: string; "initial_tag"?: string; "latest_strategy"?: string; "max_layers"?: number | null; "name": string; "platform"?: string; "project_id": number; "repository"?: string; "tag_regex"?: string; "tag_template"?: string; "version_increment"?: string };
export type ERPBaseConnection = { "endpoint"?: string; "id": number; "name": string; "server": string; "version": number };
export type ERPBaseConnections = { "items": Array<ERPBaseConnection> };
export type EnqueuedBuild = { "id": number };
export type Environment = { "arch"?: string; "catalog_version"?: number; "code": string; "config_delivery_profile"?: string; "config_policy": string; "created_at"?: string; "description": string; "docker_env"?: string; "draft_unit_count"?: number; "erp_base_image": string; "erp_base_registry_id": number | null; "erp_base_registry_version": number | null; "id": number; "isolation_message"?: string; "isolation_status"?: string; "last_release_at"?: string | null; "legacy_config_sets"?: number; "name": string; "namespace_count"?: number; "namespaces"?: Array<EnvironmentNamespace>; "platform": string; "preset_id": number | null; "preset_version": number | null; "region": string; "slice"?: string; "tier": string; "unit_count"?: number; "updated_at"?: string; "version": number };
export type EnvironmentCheckItem = { "key": string; "label": string; "message": string; "namespace_id"?: number; "status": "success" | "failed" | "skipped"; "target": string; "type": string };
export type EnvironmentCheckRun = { "failed": number; "items": Array<EnvironmentCheckItem>; "skipped": number; "success": number };
export type EnvironmentCreate = { "catalog_version"?: number; "code": string; "description"?: string; "entries"?: Array<RequestParameter>; "erp_base_image"?: string; "erp_base_registry_id"?: number | null; "erp_base_registry_version"?: number | null; "name": string; "platform"?: string; "region"?: string; "selections"?: Record<string, number>; "target_organization"?: string; "tier": string };
export type EnvironmentFieldWrite = { "base_version"?: unknown; "description"?: string; "enabled"?: boolean | null; "filename"?: string; "inherit"?: boolean; "inherit_common"?: boolean; "key"?: string; "kind"?: string; "locked"?: boolean | null; "mount_path"?: string; "referenced"?: boolean | null; "unit_id"?: number; "value"?: string | null };
export type EnvironmentNamespace = { "cluster_id": number; "id": number; "name": string; "tier": string };
export type EnvironmentNamespaceBatch = { "cluster_id": number; "items": Array<NamespaceBindingTarget> };
export type EnvironmentNamespaceBatchResult = { "associated": number };
export type EnvironmentNamespaceCandidates = { "cluster_id": number; "discovery_error"?: string; "items": Array<NamespaceCandidate> };
export type EnvironmentNamespaceRegistration = { "cluster_id": number; "environment_id": number; "id": number; "name": string; "tier": string };
export type EnvironmentNamespaceRegistrationWrite = { "cluster_id": number; "mode": "discover" | "manual"; "name": string };
export type EnvironmentRequestWrite = { "base_version": number; "entries": Array<RequestParameter>; "selections": Record<string, number>; "target_organization"?: string };
export type EnvironmentTemplateInputs = { "artifact_version"?: string; "files": Array<TemplateFile>; "missing"?: Array<string>; "mode"?: string; "profile": string; "ready"?: boolean | null; "unit_name"?: string; "workload_template"?: string };
export type EnvironmentTemplateSelection = { "template": Record<string, unknown>; "template_version_id": number; "version": number };
export type EnvironmentUnitManifest = { "can_observe"?: boolean; "config_artifact"?: Record<string, unknown>; "dependencies"?: Array<ManifestDependency>; "image"?: string; "input_version"?: string; "missing": Array<string>; "missing_fields"?: Array<Record<string, unknown>>; "mode": string; "name": string; "object_conditions"?: Array<WorkloadObjectCondition>; "objects": Array<Record<string, unknown>>; "parameters": Record<string, unknown>; "permissions": Record<string, boolean>; "placeholder"?: boolean; "preview_token"?: string; "previous_image"?: string; "ready": boolean; "render_error"?: string; "resources": Array<ManifestResource>; "target"?: Record<string, unknown>; "template"?: Record<string, unknown>; "template_version_id"?: number; "version": number };
export type EnvironmentUpdate = { "arch"?: string; "base_version"?: number | null; "config_delivery_profile"?: string; "description"?: string; "docker_env"?: string; "erp_base_image"?: string; "erp_base_registry_id"?: number | null; "erp_base_registry_version"?: number | null; "name": string; "platform"?: string; "region"?: string; "slice"?: string; "tier": string; "version"?: number | null };
export type Error = { "code": string; "detail": string };
export type GrantLimits = { "app_ids"?: Array<number>; "namespace_ids"?: Array<number>; "project_ids"?: Array<number> };
export type ImportedAccount = { "display_name": string; "enabled": boolean; "id": number; "username": string };
export type LiveSecuritySettingsUpdate = { "initial_password"?: string; "initial_password_hours"?: number; "lock_minutes"?: number; "max_login_failures"?: number; "password_min_length"?: number; "remember_hours"?: number; "session_hours"?: number };
export type LiveSecuritySettingsView = { "initial_password_hours": number; "initial_password_set": boolean; "initial_password_usable": boolean; "lock_minutes": number; "max_login_failures": number; "password_min_length": number; "remember_hours": number; "session_hours": number };
export type LiveSettingsUpdate = { "base_version"?: number | null; "build"?: Record<string, unknown>; "general"?: Record<string, unknown>; "registry"?: Record<string, unknown>; "security"?: LiveSecuritySettingsUpdate };
export type LiveSettingsView = { "build": Record<string, unknown>; "general": Record<string, unknown>; "metadata": Record<string, unknown>; "registry": Record<string, unknown>; "security": LiveSecuritySettingsView; "version": number };
export type ManifestDependency = { "consumer": string; "key"?: string; "kind": string; "name": string; "namespace": string; "optional": boolean; "path": string; "purpose": string; "status"?: string };
export type ManifestDiagnostic = { "code": string; "field"?: string; "level": string; "message"?: string; "object": string };
export type ManifestResource = { "change": string; "kind": string; "name": string; "namespace": string; "previous_yaml"?: string; "sources": Array<Record<string, unknown>>; "yaml": string };
export type NamespaceBindingTarget = { "name": string; "namespace_id"?: number };
export type NamespaceCandidate = { "kind": "associated" | "associate" | "register"; "name": string; "namespace_id"?: number; "phase"?: string };
export type PreparationWrite = { "namespace_id": number; "registry_id"?: number; "registry_version"?: number; "secret_mode": string; "secret_name"?: string };
export type ProductApp = { "display_name"?: string; "id": number; "name": string; "project_id": number; "repository"?: string };
export type ProductProject = { "apps": Array<ProductApp>; "id": number; "name": string; "slug": string };
export type ProductTree = { "items": Array<ProductProject> };
export type PublishedWorkloadPreview = { "environment_id": number; "image"?: string; "unit_id": number };
export type RecycleBlocker = { "message": string; "target": RecycleTarget };
export type RecycleCandidate = { "object": RecycleObject; "parents": Array<RecycleTarget>; "required": boolean };
export type RecycleObject = { "id": number; "name": string; "scope_id": number; "scope_type": string; "type": string };
export type RecyclePage = { "items": Array<RecycleRecord>; "total": number };
export type RecyclePreview = { "blockers": Array<RecycleBlocker>; "can_apply": boolean; "candidates": Array<RecycleCandidate>; "target": RecycleObject; "token": string };
export type RecycleRecord = { "batch_id": number; "batch_size"?: number; "batch_types"?: Array<RecycleTypeCount>; "can_restore": boolean; "deleted_at": string; "deleted_by": string; "id": number; "name": string; "restore_hint"?: string; "scope_id": number; "scope_type": string; "type": string };
export type RecycleRequest = { "preview_token"?: string; "selected"?: Array<RecycleTarget>; "target": RecycleTarget };
export type RecycleResult = { "batch_id": number; "items": Array<RecycleTarget> };
export type RecycleTarget = { "id": number; "type": string };
export type RecycleTypeCount = { "count": number; "type": string };
export type RegistryTestResult = { "authenticated": boolean; "message": string; "ok": boolean; "status": string };
export type RegistryWrite = { "ak"?: string; "auth_server"?: string | null; "base_version"?: number | null; "ca_pem"?: string | null; "enabled"?: boolean | null; "insecure"?: boolean | null; "insecure_skip_tls_verify"?: boolean | null; "name"?: string; "organization"?: string; "password"?: string; "project"?: string; "pull_ak"?: string; "pull_password"?: string; "pull_project"?: string; "pull_sk"?: string; "pull_username"?: string; "server"?: string; "sk"?: string; "tiers"?: Array<string>; "timeout"?: number | null; "username"?: string };
export type ReleaseDetail = { "approval_count": number; "approval_waived": boolean; "approvals": Array<ApprovalRecord>; "can_abort_rollout": boolean; "can_approve": boolean; "can_cancel": boolean; "can_reject": boolean; "can_resolve": boolean; "can_resume": boolean; "digest"?: string | null; "environment_id"?: number | null; "environment_name"?: string | null; "id": number; "image": string; "namespace_id": number; "namespace_name"?: string | null; "operator"?: string; "project_id": number; "project_name"?: string | null; "release_phase": string; "release_plan": ReleasePlan; "remark"?: string; "removed_objects": Array<string>; "require_admin_approval": boolean; "required_approvals": number; "review_reason"?: string; "service_id": number; "service_name"?: string | null; "status": string; "target_name"?: string };
export type ReleaseLocation = { "digest_present"?: boolean | null; "grant_ok": boolean; "image": string; "label": string; "location": string; "organization": string; "policy_ok": boolean; "repository": string };
export type ReleasePlan = { "baseline_id"?: number | null; "config_warnings"?: Array<string>; "dependencies"?: Array<ManifestDependency>; "diagnostics"?: Array<ManifestDiagnostic>; "image_changed"?: boolean | null; "release_effect"?: "no_change" | "update" | "unknown"; "release_effect_message"?: string; "resources": Array<ManifestResource>; "steps"?: Array<ReleaseStep> };
export type ReleaseStep = { "action": string; "object_key": string; "state": string; "uid"?: string; "updated_at": string };
export type ReleaseTarget = { "baseline_id"?: number | null; "candidates"?: Array<ReleaseLocation>; "cluster_id"?: number; "config_artifact"?: Record<string, unknown>; "config_warnings"?: Array<string>; "dependencies"?: Array<ManifestDependency>; "diagnostics"?: Array<ManifestDiagnostic>; "digest": string; "image_changed"?: boolean | null; "message"?: string; "message_code"?: string; "missing_fields"?: Array<Record<string, unknown>>; "namespace": string; "preview_token"?: string; "ready": boolean; "recommended_location"?: string; "registry_id"?: number | null; "registry_name"?: string; "registry_version"?: number | null; "release_effect"?: "no_change" | "update" | "unknown"; "release_effect_message"?: string; "resources": Array<ManifestResource>; "source_image": string; "steps"?: Array<ReleaseStep>; "target_image": string; "target_location"?: string; "validated"?: boolean };
export type RenderManifestRequest = { "dry_run"?: boolean; "image": string };
export type RenderManifestResult = { "baseline_id"?: number | null; "config_warnings"?: Array<string>; "dependencies"?: Array<ManifestDependency>; "diagnostics"?: Array<ManifestDiagnostic>; "image_changed"?: boolean | null; "inputs": Record<string, unknown>; "message"?: string; "objects": Array<Record<string, unknown>>; "release_effect"?: "no_change" | "update" | "unknown"; "release_effect_message"?: string; "resources": Array<ManifestResource>; "steps"?: Array<ReleaseStep>; "validated": boolean };
export type RequestParameter = { "description"?: string; "keep"?: boolean; "key": string; "secret"?: boolean; "value"?: string | null };
export type ResourceCheck = { "requirement": string };
export type ResourceSlotChange = { "key": string };
export type ResourceSlotPage = { "items": Array<Record<string, unknown>>; "total": number };
export type ResourceSlotWrite = { "name"?: string; "required": boolean; "type": string };
export type RestorePreview = { "blockers": Array<RecycleBlocker>; "can_apply": boolean; "items": Array<RecycleObject>; "online_checks": Array<RestoreTargetCheck>; "token": string };
export type RestoreRequest = { "batch_id": number; "items": Array<RecycleTarget>; "preview_token"?: string };
export type RestoreTargetCheck = { "message": string; "state": string; "target": RecycleTarget };
export type RollbackDeployment = { "preview_token": string; "target_deployment_id": number };
export type RollbackPreview = { "baseline_id"?: number | null; "config_warnings"?: Array<string>; "dependencies"?: Array<ManifestDependency>; "diagnostics"?: Array<ManifestDiagnostic>; "digest": string; "image_changed"?: boolean | null; "namespace": string; "preview_token": string; "ready": boolean; "release_effect"?: "no_change" | "update" | "unknown"; "release_effect_message"?: string; "resources": Array<ManifestResource>; "source_deployment_id": number; "steps"?: Array<ReleaseStep>; "target_image": string };
export type Scope = { "id": number; "name": string; "perms": Array<string> };
export type Session = { "deploy_enabled": boolean; "display_name": string; "email": string; "global_permissions": Array<string>; "id": number; "must_change_password": boolean; "namespaces": Array<Scope>; "permissions": Array<string>; "platform_admin": boolean; "production_environments"?: Array<number>; "production_guards"?: Record<string, string>; "projects": Array<Scope>; "site_name"?: string; "username": string; "version"?: string };
export type SubmitImageDeployment = { "config_artifact_version_id"?: number | null; "job_id": number; "location"?: string; "preview_token": string; "remark"?: string };
export type SystemFieldsBatch = { "items": Array<Record<string, unknown>> };
export type SystemFieldsSaved = { "saved": number };
export type TakeoverConfirmation = { "plan_hash": string };
export type TemplateFile = { "inputs": Array<TemplateInput>; "name": string; "object": string };
export type TemplateInput = { "editable"?: boolean; "key": string; "missing"?: boolean; "path"?: string; "sensitive"?: boolean; "source": string };
export type UnitBinding = { "alias"?: string; "resource_id": number; "version"?: number };
export type UnitCertificate = { "certificate_id": number; "mount_path": string; "version": number };
export type UnitCertificatesWrite = { "base_version": number; "certificates"?: Array<UnitCertificate>; "inherit"?: boolean };
export type UnitWrite = { "attributes"?: Record<string, string>; "base_version": number; "bindings"?: Array<UnitBinding>; "unit_resource_requirements"?: Array<string> };
export type WorkloadDefinition = { "java_opts_refs"?: boolean; "list_merge"?: string; "objects": Array<WorkloadObject>; "parameters": Array<WorkloadParameter>; "pre_stop_action"?: string };
export type WorkloadDraftPreview = { "definition": WorkloadDefinition; "environment_id": number; "parameters"?: Record<string, unknown>; "unit_id": number };
export type WorkloadDraftWrite = { "base_version": number; "definition": WorkloadDefinition };
export type WorkloadObject = { "base": string; "enabled"?: boolean | null; "key": string; "when"?: string; "yaml": string };
export type WorkloadObjectCondition = { "enabled": boolean; "kind": string; "name"?: string; "source": string };
export type WorkloadParameter = { "default"?: unknown; "name": string; "required"?: boolean; "source"?: string; "type": string };
export type WorkloadPublish = { "base_version": number };
export type WorkloadSelection = { "base_version": number; "parameters"?: Record<string, unknown>; "preview_token"?: string; "template_version_id": number };
export type WorkloadTemplateCreate = { "environment_id"?: number; "name": string; "source_version_id"?: number };
export type WorkloadTemplateInfo = { "builtin": boolean; "builtin_key"?: string; "definition"?: WorkloadDefinition | null; "draft_version": number; "environment_id"?: number | null; "id": number; "name": string; "version": number; "version_id"?: number | null; "versions"?: Array<Record<string, unknown>> };
export type WorkloadTemplatePage = { "items": Array<WorkloadTemplateInfo>; "total": number };
export type WorkloadTemplateVersion = { "definition": WorkloadDefinition; "id": number; "name": string; "number": number; "structure": Record<string, string>; "template_id": number };
export type WorkspaceSearchItem = { "code"?: string; "display_name"?: string; "environment_id"?: number; "environment_name"?: string; "id": number; "kind": "project" | "app" | "environment" | "service"; "name": string; "namespace_name"?: string; "project_id"?: number; "project_name"?: string };
export type WorkspaceSearchResult = { "items": Array<WorkspaceSearchItem> };
export const environmentTiers = [{"label":"开发","value":"dev"},{"label":"测试","value":"test"},{"label":"生产","value":"prod"}] as const;

export interface ApiEndpointResponses {
  get: {
    "/api/account/access": AccessSummary
    [path: `/api/apps/${number}`]: BuildApplication
    [path: `/api/apps/${number}/build-targets`]: BuildTargets
    [path: `/api/apps/${number}/build-versions`]: BuildVersionCatalog
    [path: `/api/apps/${number}/config-artifact-draft`]: ArtifactEditor
    [path: `/api/apps/${number}/config-artifacts`]: ConfigArtifactPage
    [path: `/api/apps/${number}/versions`]: BuildVersions
    "/api/audit/export": ConfigWorkbook
    "/api/auth/me": Session
    "/api/clusters": ConnectionPage
    [path: `/api/clusters/${number}`]: Connection
    "/api/common-render-keys": CommonRenderKeyPage
    "/api/config-artifact-template": ArtifactEditor
    [path: `/api/deployments/${number}`]: ReleaseDetail
    [path: `/api/environments/${number}`]: Environment
    [path: `/api/environments/${number}/catalog`]: CatalogPage
    [path: `/api/environments/${number}/cce-baseline`]: CCEBaselineView
    [path: `/api/environments/${number}/config-transfer/export`]: ConfigWorkbook
    [path: `/api/environments/${number}/config-transfer/template`]: ConfigWorkbook
    [path: `/api/environments/${number}/namespace-candidates`]: EnvironmentNamespaceCandidates
    [path: `/api/environments/${number}/render-keys`]: CommonRenderKeyPage
    [path: `/api/environments/${number}/resource-slots`]: ResourceSlotPage
    [path: `/api/environments/${number}/template-inputs`]: EnvironmentTemplateInputs
    [path: `/api/environments/${number}/units/${number}/manifest`]: EnvironmentUnitManifest
    [path: `/api/environments/${number}/workload-template`]: EnvironmentTemplateSelection
    "/api/environments/erp-base-connections": ERPBaseConnections
    [path: `/api/jobs/${number}`]: BuildJob
    "/api/product-tree": ProductTree
    "/api/recycle": RecyclePage
    "/api/registries": ConnectionPage
    [path: `/api/registries/${number}`]: Connection
    [path: `/api/services/${number}/config-artifact`]: ArtifactSelection
    [path: `/api/services/${number}/config-artifact-draft`]: ArtifactEditor
    [path: `/api/services/${number}/release-target`]: ReleaseTarget
    [path: `/api/services/${number}/rollback-preview`]: RollbackPreview
    "/api/system/settings": LiveSettingsView
    "/api/users": AccountPage
    [path: `/api/users/${number}/access`]: AccessSummary
    "/api/users/import/template": ConfigWorkbook
    "/api/users/initial-password": AccountPasswordStatus
    "/api/workload-templates": WorkloadTemplatePage
    [path: `/api/workload-templates/${number}`]: WorkloadTemplateInfo
    [path: `/api/workload-templates/${number}/versions/${number}`]: WorkloadTemplateVersion
    "/api/workspace/search": WorkspaceSearchResult
  }
  post: {
    "/api/apps": BuildApplication
    [path: `/api/apps/${number}/build-migration`]: BuildApplication
    [path: `/api/apps/${number}/build-migration/preview`]: BuildMigrationPreview
    [path: `/api/apps/${number}/config-artifact-draft/publish`]: ConfigArtifactInfo
    [path: `/api/apps/${number}/config-artifact-draft/reveal`]: ArtifactEditor
    [path: `/api/apps/${number}/config-artifacts`]: ConfigArtifactInfo
    [path: `/api/apps/${number}/preview`]: BuildPlan
    "/api/auth/login": Session
    "/api/bindings": BindingCreated
    "/api/bindings/batch": BindingBatchResult
    "/api/builds": EnqueuedBuild
    "/api/clusters": Connection
    [path: `/api/clusters/${number}/test`]: ClusterTestResult
    "/api/clusters/cce/discover": CCEDiscovery
    "/api/config-artifact-template/reveal": ArtifactEditor
    [path: `/api/deployments/${number}/approve`]: ApprovalDecisionResult
    [path: `/api/deployments/${number}/reject`]: ApprovalDecisionResult
    [path: `/api/deployments/${number}/resolve`]: DeploymentResume
    [path: `/api/deployments/${number}/resume`]: DeploymentResume
    "/api/environments": Environment
    [path: `/api/environments/${number}/app-bindings/preview`]: AppBindingPreview
    [path: `/api/environments/${number}/cce-baseline/apply`]: CCEBaselineResult
    [path: `/api/environments/${number}/cce-baseline/preview`]: CCEBaselinePreview
    [path: `/api/environments/${number}/checks/run`]: EnvironmentCheckRun
    [path: `/api/environments/${number}/config-copy`]: ConfigCopyResult
    [path: `/api/environments/${number}/config-copy/preview`]: ConfigCopyPreview
    [path: `/api/environments/${number}/config-transfer/apply`]: ConfigImportResult
    [path: `/api/environments/${number}/config-transfer/preview`]: ConfigImportPreview
    [path: `/api/environments/${number}/namespace-registrations`]: EnvironmentNamespaceRegistration
    [path: `/api/environments/${number}/namespaces/batch`]: EnvironmentNamespaceBatchResult
    [path: `/api/environments/${number}/resource-slots`]: ResourceSlotChange
    [path: `/api/environments/${number}/units/${number}/workload-template/preview`]: EnvironmentUnitManifest
    "/api/recycle/apply": RecycleResult
    "/api/recycle/preview": RecyclePreview
    "/api/recycle/restore": RecycleResult
    "/api/recycle/restore/preview": RestorePreview
    "/api/registries": Connection
    [path: `/api/registries/${number}/test`]: RegistryTestResult
    [path: `/api/registries/${number}/test-draft`]: RegistryTestResult
    "/api/registries/test-draft": RegistryTestResult
    [path: `/api/services/${number}/config-artifact-draft/reveal`]: ArtifactEditor
    [path: `/api/services/${number}/render`]: RenderManifestResult
    "/api/system/registry/test": RegistryTestResult
    "/api/users": AccountRecord
    [path: `/api/users/${number}/reset-password`]: AccountPasswordResetResult
    "/api/users/import/apply": AccountImportResult
    "/api/users/import/preview": AccountImportPreview
    "/api/workload-templates": WorkloadTemplateInfo
    [path: `/api/workload-templates/${number}/preview`]: EnvironmentUnitManifest
    [path: `/api/workload-templates/${number}/versions`]: WorkloadTemplateInfo
    [path: `/api/workload-templates/${number}/versions/${number}/preview`]: EnvironmentUnitManifest
  }
  put: {
    [path: `/api/apps/${number}`]: BuildApplication
    [path: `/api/apps/${number}/config-artifact-draft`]: ArtifactEditor
    [path: `/api/bindings/${number}`]: BindingUpdated
    [path: `/api/clusters/${number}`]: Connection
    "/api/config-artifact-template": ArtifactEditor
    [path: `/api/environments/${number}`]: Environment
    [path: `/api/environments/${number}/certificates/batch`]: SystemFieldsSaved
    [path: `/api/environments/${number}/system-config/batch`]: SystemFieldsSaved
    [path: `/api/environments/${number}/units/${number}/workload-template`]: EnvironmentUnitManifest
    [path: `/api/environments/${number}/workload-template`]: EnvironmentTemplateSelection
    [path: `/api/registries/${number}`]: Connection
    [path: `/api/services/${number}/config-artifact`]: ArtifactSelection
    [path: `/api/services/${number}/config-artifact-draft`]: ArtifactEditor
    [path: `/api/workload-templates/${number}/draft`]: WorkloadTemplateInfo
  }
}
