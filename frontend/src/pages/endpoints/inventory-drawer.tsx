import { useIntl } from '@umijs/max';
import { Drawer } from 'antd';
import { EndpointInventoryView } from '@/components/AIInventory';
import type { Department } from '@/services/axivow/departments';
import type { EndpointRow } from '@/services/axivow/inventory';
import EndpointOwnershipCard from './ownership-card';
import RiskPanel from './risk-panel';
import type { EndpointInventory } from './service';

export default function EndpointInventoryDrawer({
  open,
  onClose,
  loading,
  inventory,
  departments,
  onChanged,
}: {
  open: boolean;
  onClose: () => void;
  loading: boolean;
  inventory: EndpointInventory | null;
  departments: Department[];
  onChanged: () => void;
}) {
  const intl = useIntl();
  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={
        inventory?.endpoint.hostname ??
        intl.formatMessage({
          id: 'pages.endpoints.drawer.detailTitle',
          defaultMessage: '端点详情',
        })
      }
      size="large"
      styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      loading={loading}
    >
      {inventory ? (
        <>
          <EndpointOwnershipCard
            key={`ownership-${inventory.endpoint.id}`}
            endpoint={inventory.endpoint as EndpointRow}
            departments={departments}
            onChanged={onChanged}
          />
          <EndpointInventoryView
            key={inventory.endpoint.id}
            inventory={inventory}
            riskTab={
              <RiskPanel
                endpointId={inventory.endpoint.id}
                assets={inventory.assets}
              />
            }
          />
        </>
      ) : null}
    </Drawer>
  );
}
