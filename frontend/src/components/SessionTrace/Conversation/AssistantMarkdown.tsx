import XMarkdown from '@ant-design/x-markdown';

/**
 * 助手消息只按 Markdown 渲染；原始 HTML 转义为文本，避免 HTML 注入。
 */
export default function AssistantMarkdown({ text }: { text: string }) {
  return (
    <div className="conversation-assistant__body">
      <XMarkdown
        content={text}
        escapeRawHtml
        openLinksInNewTab
        className="conversation-markdown"
      />
    </div>
  );
}
