/**
 * SignInModal —— 登录弹层（#30）：Dialog 壳 + 内嵌 SignInForm。
 *
 * ⚠️ 成功后默认**整页硬跳转**（#24 的教训）：页内登录曾留下陈旧 CSRF 状态，
 * 客户端 self-heal（单飞 + reload 兜底）是保险丝，不是许可证——弹层登录的
 * 既定默认是成功即 `window.location.assign(回跳目标)` 整页导航，绝不复用
 * 页内软跳转。只有在消费方显式传入 `onSuccess` 时才尊重其软处理（此时
 * CSRF 自愈由 @ploykit/hooks 客户端层兜底）。
 *
 * 交互：X 关闭 / Esc / 点击遮罩关闭，均回调 onOpenChange(false)；
 * 焦点圈禁与层叠由 kit Dialog（@base-ui/react）原语提供。
 */
import type { ReactNode } from 'react'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '../components/ui/dialog'
import { SignInForm, loginRedirectTarget, type OAuthProviderOption } from './SignInForm'
import { hardNavigate } from './hard-navigate'
import { useLocation } from '../router'
import { useT } from '../i18n'

export interface SignInModalProps {

  resetPath?: string

  registerPath?: string

  /**
   * 注册回调（【2026-11-13 弹层形态】：弹层场景点 "Create account" 不应整页
   * 跳走——登录弹层关闭、消费方状态丢失）。传入 = footer 链接变点按钮触发
   * 本回调（注册表单/第二弹层由消费方裁决）；不传 = <a href> 整页跳转现行为。
   */
  onRegister?: () => void

  oauthProviders?: OAuthProviderOption[]

  /**
   * 自定义第三方登录区（语义同 SignInForm.renderOAuth）：非空时整块替换
   * 默认 OAuth 按钮区与分隔行。品牌化登录入口（官方 mark + 英文文案）用。
   */
  renderOAuth?: ReactNode

  enableFedLogin?: boolean

  /** 纯密码形态（语义同 SignInForm）。 */
  passwordOnly?: boolean

  /** 密码登录挂人机验证（语义同 SignInForm.turnstileOnPassword，默认关）。 */
  turnstileOnPassword?: boolean

  /**
   * 成功回调。**不传 = 默认整页硬跳转**到回跳目标（location.state.from，
   * 守卫同 loginRedirectTarget，缺省 /app）；传入则完全接管成功语义，
   * 组件不做任何导航。
   */
  onSuccess?: () => void

  /** 弹层标题（默认「登录」；同时作为 DialogTitle 供读屏定位）。 */
  title?: string

  /** 弹层副标题。 */
  description?: string

  /** 法律声明行（语义同 SignInForm.legalNote：传入即替换自动法律行）。 */
  legalNote?: ReactNode

  /** 服务条款链接（与 privacyUrl 齐备时渲染自动法律行）。 */
  termsUrl?: string

  /** 隐私政策链接（与 termsUrl 齐备时渲染自动法律行）。 */
  privacyUrl?: string

  /** 表单形态（语义同 SignInForm.flow）：'tabs' | 'email-first'。 */
  flow?: 'tabs' | 'email-first'

  open: boolean

  onOpenChange: (open: boolean) => void

  /** DialogContent 宽度档位（默认 'sm'，历史弹层视觉）。 */
  size?: 'sm' | 'md' | 'lg' | 'xl'
}

export function SignInModal({
  resetPath,
  registerPath,
  onRegister,
  oauthProviders = [],
  renderOAuth,
  enableFedLogin = false,
  passwordOnly = false,
  turnstileOnPassword = false,
  onSuccess,
  title,
  description,
  legalNote,
  termsUrl,
  privacyUrl,
  flow = 'email-first',
  open,
  onOpenChange,
  size = 'sm',
}: SignInModalProps) {
  const t = useT() // i18n（B 方案）：默认标题走字典，title prop 优先
  const modalTitle = title ?? t('auth.signIn.title')
  // 整页硬跳转的目标：与软导航同一守卫（仅站内相对路径）。
  // 注意这里独立取 location.state——不能复用表单内部的软跳转 succeed。
  const from = loginRedirectTarget(
    (useLocation().state as { from?: unknown } | null)?.from,
  )

  // onSuccess 未传：成功 → 整页硬跳转（#24）；onOpenChange(false) 无需回调——
  // 页面即将整体卸载。传入：成功语义完全归消费方，组件零导航。
  const handleSuccess = onSuccess ?? (() => { hardNavigate(from) })

  // translate="no"（审计 §3.5② 防御）：浏览器翻译扩展会往弹层 DOM 注入
  // 节点，曾致 Send code 阶段 removeChild 异常。挂 DialogContent 根 =
  // 标题/表单/错误文案整棵子树对机器翻译声明豁免（HTML 标准属性，
  // Chrome/Edge 内置及主流扩展均尊重并跳过注入）。
  // ⚠️ 这段注释必须留在 JSX 之外：写进 <Dialog> 子节点会被当成 JSXText
  // 原样渲染到页面（2026-12-18 首页导航栏泄漏回归）。
  return (
    <Dialog
      open={open}
      // 归一化为 (open: boolean) => void：base-ui 原语会附带 eventDetails 第二参
      onOpenChange={(o) => onOpenChange(o)}
    >
      <DialogContent size={size} translate="no">
        <DialogHeader>
          <DialogTitle>{modalTitle}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        <SignInForm
          resetPath={resetPath}
          registerPath={registerPath}
          onRegister={onRegister}
          oauthProviders={oauthProviders}
          renderOAuth={renderOAuth}
          enableFedLogin={enableFedLogin}
          passwordOnly={passwordOnly}
          turnstileOnPassword={turnstileOnPassword}
          onSuccess={handleSuccess}
          title={modalTitle}
          description={description}
          legalNote={legalNote}
          termsUrl={termsUrl}
          privacyUrl={privacyUrl}
          flow={flow}
          showHeading={false}
        />
      </DialogContent>
    </Dialog>
  )
}
