import { ApartmentOutlined, PlusOutlined } from '@ant-design/icons';
import { useIntl, useModel, useNavigate, useSearchParams } from '@umijs/max';
import { Alert, App, Button, Tabs } from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { PageHeader } from '@/pages/gateway/shared';
import { buildErrorMessage } from '@/requestErrorConfig';
import {
  type GatewayPolicyStatus,
  type GatewayProvider,
  type GatewayRoute,
  getCredentialStatus,
  getPolicyStatus,
  listProviders,
  listRoutes,
  publishPolicy,
  replaceProviders,
  replaceRoutes,
} from '@/services/axivow/gateway';
import type { CredentialState } from './credential-tag';
import { sameRoute } from './helpers';
import { ProviderDetailDrawer } from './provider-detail';
import { ProviderDrawer } from './provider-drawer';
import { ProviderSection } from './provider-section';
import { PublishModal, type PublishSnapshot } from './publish-modal';
import { RouteDrawer } from './route-drawer';
import { type RouteFilters, RouteTable } from './route-table';
import { useRoutesStyles } from './styles';

type TabKey = 'routes' | 'providers';

const EMPTY_FILTERS: RouteFilters = { host: '', path: '' };

type RouteDrawerState = {
  open: boolean;
  route: GatewayRoute | null;
  index: number | null;
  presetAuthMode?: 'virtual' | 'passthrough';
};

type ProviderDrawerState = {
  open: boolean;
  provider: GatewayProvider | null;
};

export default function GatewayRoutesPage() {
  const intl = useIntl();
  const { message, modal } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制按钮可见性；写操作授权由 Backend 重新校验。
  const canWrite = permissions.includes('gateway:write');
  const { styles } = useRoutesStyles();
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();

  const [tab, setTab] = useState<TabKey>('routes');
  const [routes, setRoutes] = useState<GatewayRoute[]>([]);
  const [providers, setProviders] = useState<GatewayProvider[]>([]);
  const [statuses, setStatuses] = useState<Record<string, CredentialState>>({});
  const [loadingRoutes, setLoadingRoutes] = useState(true);
  const [loadingProviders, setLoadingProviders] = useState(true);
  const [routesError, setRoutesError] = useState('');
  const [providersError, setProvidersError] = useState('');
  const [policyStatus, setPolicyStatus] = useState<GatewayPolicyStatus | null>(
    null,
  );
  const [policyStatusError, setPolicyStatusError] = useState(false);
  const [snapshot, setSnapshot] = useState<PublishSnapshot>(null);
  const [publishing, setPublishing] = useState(false);
  const [publishOpen, setPublishOpen] = useState(false);
  const [publishError, setPublishError] = useState('');
  const [filters, setFilters] = useState<RouteFilters>(EMPTY_FILTERS);
  const [routeDrawer, setRouteDrawer] = useState<RouteDrawerState>({
    open: false,
    route: null,
    index: null,
  });
  const [providerDrawer, setProviderDrawer] = useState<ProviderDrawerState>({
    open: false,
    provider: null,
  });
  const [detailProvider, setDetailProvider] = useState<GatewayProvider | null>(
    null,
  );
  const snapshotReady = useRef(false);
  const paramsApplied = useRef(false);

  const loadProviders = useCallback(async (): Promise<GatewayProvider[]> => {
    setLoadingProviders(true);
    try {
      const res = await listProviders();
      const items = res.items ?? [];
      setProviders(items);
      const entries = await Promise.all(
        items.map(async (provider) => {
          if (!provider.credential_ref) {
            return [provider.id, 'missing'] as const;
          }
          try {
            const status = await getCredentialStatus(provider.credential_ref);
            return [
              provider.id,
              status.configured ? 'configured' : 'missing',
            ] as const;
          } catch {
            return [provider.id, 'unknown'] as const;
          }
        }),
      );
      setStatuses(
        Object.fromEntries(entries) as Record<string, CredentialState>,
      );
      setProvidersError('');
      return items;
    } catch (err) {
      setProvidersError(buildErrorMessage(err));
      return [];
    } finally {
      setLoadingProviders(false);
    }
  }, []);

  const loadRoutes = useCallback(async (): Promise<GatewayRoute[]> => {
    setLoadingRoutes(true);
    try {
      const res = await listRoutes();
      const items = res.items ?? [];
      setRoutes(items);
      setRoutesError('');
      return items;
    } catch (err) {
      setRoutesError(buildErrorMessage(err));
      return [];
    } finally {
      setLoadingRoutes(false);
    }
  }, []);

  const loadPolicyStatus = useCallback(async () => {
    try {
      const status = await getPolicyStatus();
      setPolicyStatus(status);
      setPolicyStatusError(false);
    } catch {
      // 保留上一次已知状态，并显式标记读取失败，不把未知当成已发布。
      setPolicyStatusError(true);
    }
  }, []);

  useEffect(() => {
    void loadProviders();
    void loadRoutes();
    void loadPolicyStatus();
  }, [loadProviders, loadRoutes, loadPolicyStatus]);

  useEffect(() => {
    if (snapshotReady.current) return;
    if (loadingRoutes || loadingProviders || !policyStatus) return;
    if (routesError || providersError || policyStatusError) {
      snapshotReady.current = true;
      return;
    }
    if (!policyStatus.dirty) {
      setSnapshot({ routes, providers });
    }
    snapshotReady.current = true;
  }, [
    loadingRoutes,
    loadingProviders,
    policyStatus,
    policyStatusError,
    routes,
    providers,
    routesError,
    providersError,
  ]);

  const openRouteDrawer = useCallback(
    (presetAuthMode?: 'virtual' | 'passthrough') => {
      setRouteDrawer({
        open: true,
        route: null,
        index: null,
        presetAuthMode,
      });
    },
    [],
  );

  useEffect(() => {
    if (paramsApplied.current) return;
    const tabParam = searchParams.get('tab');
    const auth = searchParams.get('auth_mode');
    const action = searchParams.get('action');
    const providerParam = searchParams.get('provider');
    let touched = false;
    if (tabParam === 'providers') {
      setTab('providers');
      touched = true;
    }
    if (auth === 'virtual' || auth === 'passthrough') {
      setTab('routes');
      setFilters((current) => ({ ...current, authMode: auth }));
      touched = true;
    }
    if (providerParam) {
      setTab('routes');
      setFilters((current) => ({ ...current, provider: providerParam }));
      touched = true;
    }
    if (action === 'add') {
      setTab('routes');
      openRouteDrawer(auth === 'passthrough' ? 'passthrough' : 'virtual');
      touched = true;
    }
    if (touched) navigate('/gateway/routes', { replace: true });
    paramsApplied.current = true;
  }, [searchParams, navigate, openRouteDrawer]);

  const reloadAll = () => {
    void loadProviders();
    void loadRoutes();
    void loadPolicyStatus();
  };

  const publish = async () => {
    setPublishing(true);
    setPublishError('');
    try {
      const result = await publishPolicy();
      message.success(
        intl.formatMessage(
          {
            id: 'pages.gateway.routes.publish.success',
            defaultMessage: '发布成功：版本 #{version}',
          },
          { version: result.version },
        ),
      );
      const [nextRoutes, nextProviders] = await Promise.all([
        loadRoutes(),
        loadProviders(),
      ]);
      await loadPolicyStatus();
      setSnapshot({ routes: nextRoutes, providers: nextProviders });
      setPublishOpen(false);
    } catch (err) {
      setPublishError(buildErrorMessage(err));
    } finally {
      setPublishing(false);
    }
  };

  const deleteRoute = (route: GatewayRoute, index: number) => {
    modal.confirm({
      title: intl.formatMessage({
        id: 'pages.gateway.routes.deleteRouteConfirm',
        defaultMessage: '删除该路由？',
      }),
      content: intl.formatMessage({
        id: 'pages.gateway.routes.deleteRouteDraftNote',
        defaultMessage: '删除只更新草稿；发布后网关才会移除该路由。',
      }),
      okText: intl.formatMessage({
        id: 'pages.gateway.routes.delete',
        defaultMessage: '删除',
      }),
      okButtonProps: { danger: true },
      cancelText: intl.formatMessage({
        id: 'pages.gateway.apps.cancel',
        defaultMessage: '取消',
      }),
      onOk: async () => {
        try {
          const current = (await listRoutes()).items ?? [];
          const items = [...current];
          let target = -1;
          const candidate = items[index];
          if (candidate && sameRoute(candidate, route)) {
            target = index;
          } else {
            target = items.findIndex((item) => sameRoute(item, route));
          }
          if (target >= 0) items.splice(target, 1);
          await replaceRoutes(items);
          message.success(
            intl.formatMessage({
              id: 'pages.gateway.routes.routeDraftDeleted',
              defaultMessage: '路由已删除为草稿；发布后网关才会拉取。',
            }),
          );
          await Promise.all([loadRoutes(), loadPolicyStatus()]);
        } catch (err) {
          message.error(buildErrorMessage(err));
        }
      },
    });
  };

  const deleteProvider = (provider: GatewayProvider, routeCount: number) => {
    if (routeCount > 0) {
      message.warning(
        intl.formatMessage(
          {
            id: 'pages.gateway.routes.provider.deleteInUse',
            defaultMessage:
              '仍有 {count} 条路由引用该上游服务，请先修改或删除这些路由。',
          },
          { count: routeCount },
        ),
      );
      return;
    }
    modal.confirm({
      title: intl.formatMessage(
        {
          id: 'pages.gateway.routes.provider.deleteConfirm',
          defaultMessage: '删除上游服务「{name}」？',
        },
        { name: provider.id },
      ),
      content: intl.formatMessage({
        id: 'pages.gateway.routes.provider.deleteDraftNote',
        defaultMessage: '删除只更新草稿；发布后网关才会移除该上游服务。',
      }),
      okText: intl.formatMessage({
        id: 'pages.gateway.routes.delete',
        defaultMessage: '删除',
      }),
      okButtonProps: { danger: true },
      cancelText: intl.formatMessage({
        id: 'pages.gateway.apps.cancel',
        defaultMessage: '取消',
      }),
      onOk: async () => {
        try {
          const current = (await listProviders()).items ?? [];
          await replaceProviders(
            current.filter((item) => item.id !== provider.id),
          );
          message.success(
            intl.formatMessage({
              id: 'pages.gateway.routes.provider.draftDeleted',
              defaultMessage: '上游服务已删除为草稿；发布后网关才会拉取。',
            }),
          );
          await Promise.all([loadProviders(), loadPolicyStatus()]);
        } catch (err) {
          message.error(buildErrorMessage(err));
        }
      },
    });
  };

  const otherRoutes = useMemo(
    () =>
      routeDrawer.index === null
        ? routes
        : routes.filter((_, index) => index !== routeDrawer.index),
    [routes, routeDrawer.index],
  );

  const loadError = routesError || providersError;

  return (
    <div className={styles.page}>
      <PageHeader
        icon={<ApartmentOutlined />}
        title={intl.formatMessage({
          id: 'pages.gateway.routes.title',
          defaultMessage: '模型与路由',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.routes.description',
          defaultMessage:
            '配置请求入口匹配、转发上游与响应策略。保存只更新草稿；发布后网关按版本拉取。',
        })}
        actions={
          canWrite ? (
            tab === 'routes' ? (
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={() => openRouteDrawer()}
              >
                {intl.formatMessage({
                  id: 'pages.gateway.routes.addRoute',
                  defaultMessage: '新增路由',
                })}
              </Button>
            ) : (
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={() =>
                  setProviderDrawer({ open: true, provider: null })
                }
              >
                {intl.formatMessage({
                  id: 'pages.gateway.routes.addProvider',
                  defaultMessage: '添加上游服务',
                })}
              </Button>
            )
          ) : undefined
        }
      />

      {loadError ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.gateway.routes.loadConfigFailed',
            defaultMessage: '网关配置加载失败',
          })}
          description={loadError}
          action={
            <Button size="small" onClick={reloadAll}>
              {intl.formatMessage({
                id: 'pages.gateway.apps.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}

      <Tabs
        activeKey={tab}
        onChange={(key) => setTab(key as TabKey)}
        items={[
          {
            key: 'routes',
            label: intl.formatMessage({
              id: 'pages.gateway.routes.tab.routes',
              defaultMessage: '路由',
            }),
            children: (
              <RouteTable
                routes={routes}
                providers={providers}
                statuses={statuses}
                loading={loadingRoutes}
                filters={filters}
                canWrite={canWrite}
                policyStatus={policyStatus}
                policyStatusError={policyStatusError}
                publishing={publishing}
                onFiltersChange={setFilters}
                onResetFilters={() => setFilters(EMPTY_FILTERS)}
                onAddRoute={() => openRouteDrawer()}
                onAddProvider={() =>
                  setProviderDrawer({ open: true, provider: null })
                }
                onEdit={(route, index) =>
                  setRouteDrawer({
                    open: true,
                    route,
                    index,
                  })
                }
                onDelete={deleteRoute}
                onViewProvider={setDetailProvider}
                onPublish={() => {
                  setPublishError('');
                  setPublishOpen(true);
                }}
              />
            ),
          },
          {
            key: 'providers',
            label: intl.formatMessage({
              id: 'pages.gateway.routes.tab.providers',
              defaultMessage: '上游服务',
            }),
            children: (
              <ProviderSection
                providers={providers}
                statuses={statuses}
                routes={routes}
                loading={loadingProviders}
                error={providersError}
                canWrite={canWrite}
                onRefresh={() => void loadProviders()}
                onAdd={() => setProviderDrawer({ open: true, provider: null })}
                onEdit={(provider) =>
                  setProviderDrawer({ open: true, provider })
                }
                onDelete={deleteProvider}
                onViewRoutes={(providerID) => {
                  setFilters({ host: '', path: '', provider: providerID });
                  setTab('routes');
                }}
              />
            ),
          },
        ]}
      />

      <RouteDrawer
        open={routeDrawer.open}
        route={routeDrawer.route}
        originalIndex={routeDrawer.index}
        providers={providers}
        otherRoutes={otherRoutes}
        presetAuthMode={routeDrawer.presetAuthMode}
        onClose={() =>
          setRouteDrawer({ open: false, route: null, index: null })
        }
        onSaved={async () => {
          await Promise.all([loadRoutes(), loadPolicyStatus()]);
        }}
        onProvidersChanged={async () => {
          await loadProviders();
        }}
      />

      <ProviderDrawer
        open={providerDrawer.open}
        provider={providerDrawer.provider}
        credentialState={
          providerDrawer.provider
            ? statuses[providerDrawer.provider.id]
            : 'missing'
        }
        onClose={() => setProviderDrawer({ open: false, provider: null })}
        onSaved={async () => {
          await Promise.all([loadProviders(), loadPolicyStatus()]);
        }}
      />

      <ProviderDetailDrawer
        provider={detailProvider}
        credentialState={
          detailProvider
            ? (statuses[detailProvider.id] ?? 'unknown')
            : 'unknown'
        }
        linkedRoutes={routes.filter(
          (route) => route.provider === detailProvider?.id,
        )}
        canWrite={canWrite}
        onClose={() => setDetailProvider(null)}
        onEdit={(provider) => {
          setDetailProvider(null);
          setProviderDrawer({ open: true, provider });
        }}
      />

      <PublishModal
        open={publishOpen}
        routes={routes}
        providers={providers}
        snapshot={snapshot}
        publishing={publishing}
        error={publishError}
        onClose={() => setPublishOpen(false)}
        onConfirm={() => void publish()}
      />
    </div>
  );
}
