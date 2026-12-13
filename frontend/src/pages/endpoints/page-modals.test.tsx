import { App as AntApp } from 'antd';
import { describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import EndpointPageModals, { type ConfirmAction } from './page-modals';

function renderModals(confirmAction: ConfirmAction | null) {
  const onCancelConfirm = vi.fn();
  const onSubmitConfirm = vi.fn();
  return {
    onCancelConfirm,
    onSubmitConfirm,
    ui: (
      <AntApp>
        <EndpointPageModals
          confirmAction={confirmAction}
          confirmReason="回归测试"
          onConfirmReasonChange={() => {}}
          confirming={false}
          onCancelConfirm={onCancelConfirm}
          onSubmitConfirm={onSubmitConfirm}
          deleteTarget={null}
          deleteReason=""
          onDeleteReasonChange={() => {}}
          deleting={false}
          onCancelDelete={() => {}}
          onSubmitDelete={() => {}}
          installOpen={false}
          onCloseInstall={() => {}}
          assignDeptIds={null}
          departments={[]}
          onCloseAssignDept={() => {}}
          assignOwnerIds={null}
          assignOwnerInitial={null}
          onCloseAssignOwner={() => {}}
          onAssigned={() => {}}
        />
      </AntApp>
    ),
  };
}

// 同一个 confirmAction 曾同时命中新旧两个确认弹窗，页面上叠出两层对话框。
// 同一次确认动作只能渲染一个对话框。
describe('EndpointPageModals confirm dialog', () => {
  it('renders a single dispatch dialog for uninstall', async () => {
    await render(
      renderModals({
        kind: 'uninstall',
        id: 'ep-1',
        hostname: 'host-a',
      }).ui,
    );

    await expect.element(page.getByText(/向「host-a」下发卸载/)).toBeVisible();
    expect(page.getByRole('dialog').elements()).toHaveLength(1);
    expect(page.getByText('确认下发远程卸载').elements()).toHaveLength(0);
  });

  it('renders a single dispatch dialog for revoke', async () => {
    await render(
      renderModals({
        kind: 'revoke',
        id: 'ep-1',
        hostname: 'host-a',
      }).ui,
    );

    await expect
      .element(page.getByRole('dialog', { name: '下发撤销' }))
      .toBeVisible();
    expect(page.getByRole('dialog').elements()).toHaveLength(1);
  });
});
