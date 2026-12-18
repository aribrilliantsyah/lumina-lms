<template>
	<section class="space-y-5" data-testid="certificate-design-editor">
		<div
			v-if="!isActive"
			class="rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
		>
			<div class="flex flex-wrap items-center justify-between gap-3">
				<div>
					<h2 class="text-base font-semibold text-ink-gray-9">
						{{ __('Desain & Pengaturan Sertifikat') }}
					</h2>
					<p class="mt-1 text-sm text-ink-gray-5">
						{{
							defaultDesignJson
								? __(
										'Saat ini memakai Pengaturan Sertifikat Default (atau template Print Format jika dipilih). Aktifkan editor bila ingin menyesuaikan sertifikat ini.'
									)
								: __(
										'Aktifkan editor desain untuk mengatur template, warna, ukuran kertas, tipografi, logo, tanda tangan, dan QR verifikasi.'
									)
						}}
					</p>
				</div>
				<div class="flex flex-wrap items-center gap-2">
					<Button
						v-if="defaultDesignJson"
						data-testid="load-default-design"
						@click="loadDefaultDesign"
					>
						{{ __('Muat Pengaturan Default') }}
					</Button>
					<Button
						variant="solid"
						data-testid="enable-custom-design"
						@click="enableEditor"
					>
						{{ __('Kustomisasi Desain') }}
					</Button>
				</div>
			</div>
		</div>

		<template v-else>
			<div
				v-if="!alwaysOpen"
				class="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-outline-gray-2 bg-surface-base px-4 py-3"
			>
				<div class="text-sm text-ink-gray-6">
					{{ __('Desain kustom aktif untuk sertifikat ini.') }}
				</div>
				<div class="flex flex-wrap items-center gap-2">
					<Button
						v-if="defaultDesignJson"
						size="sm"
						@click="loadDefaultDesign"
					>
						{{ __('Muat Pengaturan Default') }}
					</Button>
					<Button size="sm" @click="disableEditor">
						{{ __('Gunakan Template Standar') }}
					</Button>
				</div>
			</div>

			<div
				:class="
					previewLayout === 'side'
						? 'grid items-start gap-5 xl:grid-cols-[minmax(0,0.92fr)_minmax(460px,1.08fr)]'
						: 'space-y-5'
				"
			>
				<!-- Live Preview Panel -->
				<aside
					class="min-w-0 rounded-2xl border border-outline-gray-2 bg-surface-base p-4 shadow-sm sm:p-5"
					:class="
						previewLayout === 'side'
							? 'xl:sticky xl:top-20 xl:order-2 xl:self-start'
							: ''
					"
				>
					<div class="flex flex-wrap items-center justify-between gap-2">
						<div class="flex flex-wrap items-center gap-2">
							<span class="text-sm font-semibold text-ink-gray-9">
								{{ __('Preview Sertifikat') }}
							</span>
							<span
								class="inline-flex items-center rounded-full bg-surface-gray-2 px-2.5 py-0.5 text-xs font-medium text-ink-gray-6"
							>
								{{ currentPaper.label }} ({{ currentPaper.widthPt }} &times;
								{{ currentPaper.heightPt }} pt)
							</span>
							<span
								class="inline-flex items-center rounded-full bg-blue-50 px-2.5 py-0.5 text-xs font-semibold text-blue-700"
							>
								Skala {{ Math.round((previewScale || 1) * 100) }}%
							</span>
						</div>
						<div
							class="inline-flex items-center rounded-lg border border-outline-gray-2 bg-surface-gray-1 p-0.5 text-xs font-semibold"
						>
							<button
								type="button"
								class="rounded-md px-2.5 py-1 transition"
								:class="
									previewLayout !== 'side'
										? 'bg-white text-blue-700 shadow-sm'
										: 'text-ink-gray-6 hover:text-ink-gray-9'
								"
								@click="setPreviewLayout('top')"
							>
								Atas 100%
							</button>
							<button
								type="button"
								class="rounded-md px-2.5 py-1 transition"
								:class="
									previewLayout === 'side'
										? 'bg-white text-blue-700 shadow-sm'
										: 'text-ink-gray-6 hover:text-ink-gray-9'
								"
								@click="setPreviewLayout('side')"
							>
								Samping Sticky
							</button>
						</div>
					</div>

					<div
						ref="previewViewportEl"
						class="mt-3 flex w-full justify-center overflow-hidden"
					>
						<div class="relative shrink-0" :style="previewFrameStyle">
							<div
								data-certificate-preview
								class="relative flex flex-col overflow-hidden text-center ring-1 ring-slate-200"
								:class="
									design.designType === 'background' && design.backgroundPath
										? 'cursor-grab active:cursor-grabbing'
										: ''
								"
								:style="previewSheetCombinedStyle"
								@pointerdown="startBackgroundDrag"
							>
								<img
									v-if="
										design.designType === 'background' && design.backgroundPath
									"
									:src="design.backgroundPath"
									alt=""
									class="pointer-events-none absolute inset-0 h-full w-full select-none object-cover"
									draggable="false"
									:style="backgroundTransformStyle"
								/>

								<!-- Template Accents -->
								<div
									v-if="
										design.designType === 'template' &&
										design.templateKey === 'ribbon'
									"
									class="absolute inset-y-0 z-0"
									:style="{
										left: '5.5%',
										width: '5.7%',
										background: currentPalette.accent,
									}"
								/>
								<div
									v-if="
										design.designType === 'template' &&
										design.templateKey === 'frame'
									"
									class="pointer-events-none absolute z-0"
									:style="{
										top: '3.2cqi',
										bottom: '3.2cqi',
										left: '3.2cqi',
										right: '3.2cqi',
										borderRadius: '1.6cqi',
										borderWidth: '0.5cqi',
										borderStyle: 'solid',
										borderColor: currentPalette.accent,
									}"
								/>
								<div
									v-if="
										design.designType === 'template' &&
										design.templateKey === 'split'
									"
									class="absolute inset-y-0 left-0 z-0 w-[31%]"
									:style="{ background: currentPalette.accent }"
								/>
								<div
									v-if="
										design.designType === 'template' &&
										design.templateKey === 'editorial'
									"
									class="absolute z-0"
									:style="{
										left: '6cqi',
										top: '3.5cqi',
										width: '17cqi',
										height: '0.9cqi',
										background: currentPalette.accent,
									}"
								/>
								<div
									v-if="
										design.designType === 'template' &&
										design.templateKey === 'bold'
									"
									class="pointer-events-none absolute z-0"
									:style="{
										left: '97.5%',
										top: '50%',
										width: '27cqi',
										height: '160%',
										transform: 'translate(-50%,-50%) rotate(12deg)',
										background: currentPalette.accent,
									}"
								/>

								<!-- Content Container -->
								<div
									class="relative z-10 flex h-full w-full flex-col"
									style="padding: 6cqi"
								>
									<div
										class="flex min-h-0 w-full flex-1 flex-col"
										:class="[
											design.showContentPanel
												? 'backdrop-blur-[1px] ring-1 ring-white/70'
												: '',
											contentLayoutClass,
										]"
										:style="contentPanelStyle"
									>
										<!-- Header -->
										<div
											class="w-full"
											:class="
												design.designType === 'template' &&
												design.templateKey === 'editorial'
													? 'max-w-[72%]'
													: ''
											"
											:style="{
												paddingBottom:
													isTextVisible('organizationName') ||
													isTextVisible('titleText')
														? ptCqi(20)
														: undefined,
											}"
										>
											<p
												v-show="isTextVisible('organizationName')"
												class="uppercase"
												:style="textStyleCss('organizationName')"
											>
												{{
													(
														design.organizationName || 'Lumina LMS'
													).toUpperCase()
												}}
											</p>
											<h3
												v-show="isTextVisible('titleText')"
												:style="[
													textStyleCss('titleText'),
													{
														marginTop: isTextVisible('organizationName')
															? ptCqi(12)
															: '0',
													},
												]"
											>
												{{ design.titleText || 'Sertifikat Partisipasi' }}
											</h3>
										</div>

										<!-- Main Recipient & Program Block -->
										<div
											class="w-full"
											:class="
												design.designType === 'template' &&
												design.templateKey === 'split'
													? 'ml-auto max-w-[62%]'
													: 'mx-auto max-w-[86%]'
											"
										>
											<p
												v-show="isTextVisible('certificateNumber')"
												:style="textStyleCss('certificateNumber')"
											>
												{{ previewNumberText }}
											</p>
											<p
												v-show="isTextVisible('recipientLabel')"
												:style="[
													textStyleCss('recipientLabel'),
													{ marginTop: ptCqi(10) },
												]"
											>
												Diberikan kepada
											</p>
											<p
												v-show="isTextVisible('recipientName')"
												:style="[
													textStyleCss('recipientName'),
													{ marginTop: ptCqi(14) },
												]"
											>
												{{ memberName || 'Nama Peserta' }}
											</p>
											<p
												v-show="isTextVisible('institution')"
												:style="[
													textStyleCss('institution'),
													{ marginTop: ptCqi(12) },
												]"
											>
												{{ institutionName || 'Nama Instansi' }}
											</p>
											<p
												v-show="isTextVisible('bodyText')"
												:style="[
													textStyleCss('bodyText'),
													{ marginTop: ptCqi(12) },
												]"
											>
												{{
													design.bodyText ||
													'Diberikan kepada peserta atas partisipasi aktif dalam kegiatan ini.'
												}}
											</p>
											<p
												v-show="isTextVisible('eventName')"
												:style="[
													textStyleCss('eventName'),
													{ marginTop: ptCqi(14) },
												]"
											>
												{{ courseTitle || 'Nama Kursus / Program' }}
											</p>
										</div>

										<!-- Footer & Multi Signatures -->
										<div
											class="grid w-full items-end text-left"
											:class="footerContainerClass"
											:style="{
												gap: ptCqi(currentPaper.widthPt * 0.018),
												paddingTop: ptCqi(14),
											}"
										>
											<div
												v-show="hasLeftFooter"
												:class="
													design.signatures.length === 2 &&
													design.signatureLayout === 'left_right'
														? 'order-2 text-center'
														: design.signatures.length === 2 &&
															  design.signatureLayout === 'left_center'
															? 'order-3 text-left'
															: 'order-1 text-left'
												"
											>
												<p
													v-show="isTextVisible('dateLabel')"
													:style="textStyleCss('dateLabel')"
												>
													Tanggal sertifikat
												</p>
												<p
													v-show="isTextVisible('issueDate')"
													:style="[
														textStyleCss('issueDate'),
														{
															marginTop: isTextVisible('dateLabel')
																? ptCqi(4)
																: '0',
														},
													]"
												>
													{{ previewIssueDateText }}
												</p>
												<p
													v-show="isTextVisible('footerText')"
													:style="[
														textStyleCss('footerText'),
														{
															marginTop:
																isTextVisible('dateLabel') ||
																isTextVisible('issueDate')
																	? ptCqi(8)
																	: '0',
														},
													]"
												>
													{{
														design.footerText ||
														'Terima kasih telah menjadi bagian dari kegiatan ini.'
													}}
												</p>
											</div>

											<div
												v-show="!hasLeftFooter && design.signatures.length === 1"
												class="order-1"
											/>
											<div
												v-show="
													!hasLeftFooter &&
													design.signatures.length === 2 &&
													design.signatureLayout === 'left_right'
												"
												class="order-2"
											/>

											<div
												v-show="design.signatures.length > 0"
												:class="
													design.signatures.length === 2 &&
													(design.signatureLayout === 'left_center' ||
														design.signatureLayout === 'left_right')
														? 'contents'
														: 'order-2 grid items-end'
												"
												:style="
													design.signatures.length === 2 &&
													(design.signatureLayout === 'left_center' ||
														design.signatureLayout === 'left_right')
														? undefined
														: {
																gridTemplateColumns: `repeat(${Math.max(1, design.signatures.length)}, minmax(0, 1fr))`,
																gap: ptCqi(currentPaper.widthPt * 0.0135),
															}
												"
											>
												<div
													v-for="(sig, sigIndex) in design.signatures"
													:key="sig.id"
													class="text-center"
													:class="
														design.signatures.length === 2 &&
														design.signatureLayout === 'left_right'
															? sigIndex === 0
																? 'order-1'
																: 'order-3'
															: design.signatures.length === 2 &&
																  design.signatureLayout === 'left_center'
																? sigIndex === 0
																	? 'order-1'
																	: 'order-2'
																: ''
													"
												>
													<img
														v-if="sig.signatureUrl"
														:src="sig.signatureUrl"
														alt=""
														class="mx-auto object-contain"
														:style="signatureImageStyle(sig)"
													/>
													<div
														v-show="
															(isTextVisible('signerName') &&
																(sig.signerName ||
																	design.signatures.length === 1)) ||
															(isTextVisible('signerTitle') &&
																(sig.signerTitle ||
																	design.signatures.length === 1)) ||
															sig.signatureUrl
														"
														class="mx-auto"
														:style="{
															width: `min(100%, clamp(${ptCqi(96)}, 80%, ${ptCqi(170)}))`,
															height: `max(1px, ${ptCqi(1)})`,
															background: withoutPanelDark
																? '#94a3b8'
																: '#334155',
														}"
													/>
													<p
														v-show="
															isTextVisible('signerName') &&
															(sig.signerName ||
																design.signatures.length === 1)
														"
														class="truncate"
														:style="[
															textStyleCss('signerName'),
															{ marginTop: ptCqi(6) },
														]"
													>
														{{
															sig.signerName ||
															(design.signatures.length === 1
																? 'Nama penanda tangan'
																: '')
														}}
													</p>
													<p
														v-show="
															isTextVisible('signerTitle') &&
															(sig.signerTitle ||
																design.signatures.length === 1)
														"
														class="truncate"
														:style="[
															textStyleCss('signerTitle'),
															{ marginTop: ptCqi(2) },
														]"
													>
														{{
															sig.signerTitle ||
															(design.signatures.length === 1 ? 'Jabatan' : '')
														}}
													</p>
												</div>
											</div>
										</div>
									</div>
								</div>

								<!-- Draggable Multi-Logos -->
								<template v-for="(logo, index) in design.logos" :key="logo.id">
									<img
										v-if="logo.url"
										:src="logo.url"
										alt=""
										data-certificate-logo
										class="absolute z-30 cursor-grab touch-none select-none object-contain active:cursor-grabbing"
										draggable="false"
										:style="logoTransformStyle(logo)"
										@pointerdown.stop="startLogoDrag($event, index)"
									/>
								</template>

								<!-- Draggable QR Code Verification -->
								<div
									v-if="design.showQrCode"
									data-certificate-qr
									class="absolute z-30 flex cursor-grab touch-none select-none items-center justify-center rounded-[0.6cqi] bg-white p-[0.3cqi] ring-1 ring-slate-200 active:cursor-grabbing"
									draggable="false"
									title="QR Code Verifikasi (Seret untuk atur posisi)"
									:style="qrTransformStyle"
									@pointerdown.stop="startQrDrag"
								>
									<svg
										class="h-full w-full text-slate-800"
										viewBox="0 0 24 24"
										fill="currentColor"
									>
										<path
											d="M2 2h8v8H2V2zm2 2v4h4V4H4zm10-2h8v8h-8V2zm2 2v4h4V4h-4zM2 14h8v8H2v-8zm2 2v4h4v-4H4zm14 0h4v4h-4v-4zm-4-2h2v2h-2v-2zm0 4h2v2h-2v-2zm2-2h2v2h-2v-2zm2 4h2v2h-2v-2zm-6-2h2v2h-2v-2zm4-4h2v2h-2v-2zM5 5h2v2H5V5zm12 0h2v2h-2V5zM5 17h2v2H5v-2z"
										/>
									</svg>
								</div>
							</div>
						</div>
					</div>

					<p class="mt-4 text-xs leading-5 text-ink-gray-5">
						{{
							__(
								'Preview memakai skala proporsional. Nama peserta, tanggal, nomor sertifikat, dan QR verifikasi akan mengikuti data sertifikat saat PDF dibuat.'
							)
						}}
					</p>
				</aside>

				<!-- Controls Column -->
				<div
					class="min-w-0"
					:class="
						previewLayout === 'side' ? 'space-y-5 xl:order-1' : 'space-y-4'
					"
				>
					<!-- Section Tabs when Atas 100% -->
					<div
						v-show="previewLayout !== 'side'"
						class="flex flex-wrap items-center justify-between gap-2 rounded-2xl border border-outline-gray-2 bg-surface-base p-2"
					>
						<div class="flex flex-wrap items-center gap-1.5">
							<button
								v-for="tab in editorSections"
								:key="tab.key"
								type="button"
								class="rounded-xl px-3 py-1.5 text-xs font-semibold transition"
								:class="
									editorSection === tab.key
										? tab.key === 'all'
											? 'bg-slate-900 text-white shadow-sm'
											: 'bg-blue-600 text-white shadow-sm'
										: 'text-ink-gray-6 hover:bg-surface-gray-2'
								"
								@click="editorSection = tab.key"
							>
								{{ tab.label }}
							</button>
						</div>
						<span class="px-2 text-[11px] text-ink-gray-4">
							{{ __('Pilih bagian agar preview 100% tetap terlihat saat edit') }}
						</span>
					</div>

					<div
						:class="
							previewLayout === 'side'
								? 'space-y-5'
								: 'grid items-start gap-5 lg:grid-cols-2'
						"
					>
						<!-- SECTION: GENERAL & DESIGN -->
						<div
							v-show="isSectionVisible('general')"
							class="rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
						>
							<div class="flex items-start justify-between gap-4">
								<div>
									<p class="font-semibold text-ink-gray-9">
										{{ __('Pengaturan E-Sertifikat') }}
									</p>
									<p class="mt-1 text-sm leading-6 text-ink-gray-5">
										{{
											__(
												'Pilih tampilan desain, ukuran kertas, format nomor, dan elemen sertifikat.'
											)
										}}
									</p>
								</div>
								<label
									v-if="showEnableToggle"
									class="inline-flex cursor-pointer items-center gap-2 rounded-full border border-outline-gray-2 bg-surface-gray-1 px-3 py-2 text-sm font-semibold text-ink-gray-8"
								>
									<input
										v-model="design.isEnabled"
										type="checkbox"
										class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
									/>
									<span>{{ __('Aktif') }}</span>
								</label>
							</div>

							<div class="mt-5 grid gap-4 sm:grid-cols-2">
								<div>
									<label class="mb-1.5 block text-xs font-semibold text-ink-gray-7">
										{{ __('Desain') }}
									</label>
									<select
										v-model="design.designType"
										class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
									>
										<option value="template">{{ __('Pakai template') }}</option>
										<option value="background">
											{{ __('Upload background') }}
										</option>
									</select>
								</div>
								<div>
									<label class="mb-1.5 block text-xs font-semibold text-ink-gray-7">
										{{ __('Ukuran kertas') }}
									</label>
									<select
										v-model="design.paperSize"
										class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
									>
										<option
											v-for="paper in paperSizes"
											:key="paper.key"
											:value="paper.key"
										>
											{{ paper.label }}
										</option>
									</select>
								</div>
							</div>
						</div>

						<!-- Template / Background Picker Card -->
						<div
							v-show="isSectionVisible('general')"
							class="rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
						>
							<div v-show="design.designType === 'template'" class="space-y-5">
								<div>
									<label class="block text-sm font-semibold text-ink-gray-9">
										{{ __('Desain template') }}
									</label>
									<p class="text-xs leading-5 text-ink-gray-5">
										{{
											__(
												'Pilih komposisi sertifikat. Warna bisa diatur terpisah di bawahnya.'
											)
										}}
									</p>
								</div>

								<div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
									<label
										v-for="tpl in templates"
										:key="tpl.key"
										class="relative cursor-pointer overflow-hidden rounded-xl border p-3 transition"
										:class="
											design.templateKey === tpl.key
												? 'border-blue-500 bg-blue-50/70 ring-1 ring-blue-500'
												: 'border-outline-gray-2 bg-surface-base hover:border-blue-300'
										"
									>
										<input
											v-model="design.templateKey"
											type="radio"
											:value="tpl.key"
											class="sr-only left-0 top-0"
										/>
										<span
											class="relative block h-20 overflow-hidden rounded-lg bg-slate-50"
											:style="miniStyle(tpl.key)"
										>
											<span
												v-if="tpl.key === 'ribbon'"
												class="absolute inset-y-0 left-3 w-5 bg-white/45"
											/>
											<span
												v-if="tpl.key === 'frame'"
												class="absolute inset-2 rounded border-2 border-white/70"
											/>
											<span
												v-if="tpl.key === 'split'"
												class="absolute inset-y-0 left-0 w-1/3 bg-white/55"
											/>
											<span
												v-if="tpl.key === 'editorial'"
												class="absolute left-3 top-3 h-2 w-20 bg-white/70"
											/>
											<span
												v-if="tpl.key === 'bold'"
												class="absolute -right-8 top-0 h-28 w-20 rotate-12 bg-white/50"
											/>
											<span
												class="absolute bottom-3 left-3 h-1.5 w-20 rounded bg-white/80"
											/>
											<span
												class="absolute bottom-6 left-3 h-1.5 w-12 rounded bg-white/60"
											/>
										</span>
										<span
											class="mt-3 block text-sm font-semibold text-ink-gray-9"
										>
											{{ tpl.label }}
										</span>
										<span
											class="mt-1 block text-xs leading-5 text-ink-gray-5"
										>
											{{ tpl.description }}
										</span>
									</label>
								</div>

								<div>
									<label class="mb-2 block text-sm font-semibold text-ink-gray-9">
										{{ __('Warna template') }}
									</label>
									<div class="grid gap-2 sm:grid-cols-3">
										<label
											v-for="pal in palettes"
											:key="pal.key"
											class="relative flex cursor-pointer items-center gap-3 overflow-hidden rounded-xl border p-3 transition"
											:class="
												design.templateColor === pal.key
													? 'border-blue-500 bg-blue-50/70 ring-1 ring-blue-500'
													: 'border-outline-gray-2 bg-surface-base hover:border-blue-300'
											"
										>
											<input
												v-model="design.templateColor"
												type="radio"
												:value="pal.key"
												class="sr-only left-0 top-0"
											/>
											<span
												class="flex h-8 w-8 overflow-hidden rounded-full ring-1 ring-slate-200"
											>
												<span
													class="h-full flex-1"
													:style="{ background: pal.accent }"
												/>
												<span
													class="h-full flex-1"
													:style="{ background: pal.soft }"
												/>
											</span>
											<span class="text-sm font-semibold text-ink-gray-9">
												{{ pal.label }}
											</span>
										</label>
									</div>
								</div>
							</div>

							<!-- Background Upload -->
							<div v-show="design.designType === 'background'" class="space-y-3">
								<label class="block text-sm font-semibold text-ink-gray-9">
									{{ __('Background sertifikat') }}
								</label>
								<div class="flex flex-wrap items-center gap-2">
									<FileUploader
										:fileTypes="imageTypes"
										:private="false"
										:validateFile="validateImage"
										@success="(file) => (design.backgroundPath = file.file_url)"
									>
										<template #default="{ openFileSelector, uploading }">
											<Button :loading="uploading" @click="openFileSelector">
												{{
													design.backgroundPath
														? __('Ganti Background')
														: __('Upload Background')
												}}
											</Button>
										</template>
									</FileUploader>
									<Button
										v-if="design.backgroundPath"
										theme="red"
										variant="ghost"
										@click="design.backgroundPath = ''"
									>
										{{ __('Hapus') }}
									</Button>
								</div>
								<p class="text-xs leading-5 text-ink-gray-5">
									{{
										__(
											'Gunakan gambar rasio landscape. Seret background langsung di preview untuk mengatur posisi. JPG, PNG, atau WebP.'
										)
									}}
								</p>
								<div
									v-if="design.backgroundPath"
									class="grid gap-3 rounded-xl bg-surface-gray-1 p-3 ring-1 ring-outline-gray-2 sm:grid-cols-3"
								>
									<label class="text-xs font-semibold text-ink-gray-7">
										Geser X ({{ design.backgroundOffsetX }}%)
										<input
											v-model.number="design.backgroundOffsetX"
											class="mt-2 w-full accent-blue-600"
											type="range"
											min="-50"
											max="50"
											step="1"
										/>
									</label>
									<label class="text-xs font-semibold text-ink-gray-7">
										Geser Y ({{ design.backgroundOffsetY }}%)
										<input
											v-model.number="design.backgroundOffsetY"
											class="mt-2 w-full accent-blue-600"
											type="range"
											min="-50"
											max="50"
											step="1"
										/>
									</label>
									<label class="text-xs font-semibold text-ink-gray-7">
										Zoom ({{ Number(design.backgroundScale || 1).toFixed(2) }}x)
										<input
											v-model.number="design.backgroundScale"
											class="mt-2 w-full accent-blue-600"
											type="range"
											min="0.5"
											max="2"
											step="0.05"
										/>
									</label>
								</div>
								<img
									v-if="design.backgroundPath"
									:src="design.backgroundPath"
									alt=""
									class="h-28 w-full rounded-xl object-cover ring-1 ring-outline-gray-2"
								/>
							</div>

							<!-- Content Panel Toggle & Opacity -->
							<label
								class="mt-5 flex cursor-pointer items-start gap-3 rounded-xl bg-surface-gray-1 p-4 text-sm text-ink-gray-6 ring-1 ring-outline-gray-2"
							>
								<input
									v-model="design.showContentPanel"
									type="checkbox"
									class="mt-1 rounded border-slate-300 text-blue-600 focus:ring-blue-500"
								/>
								<span>
									<span class="block font-semibold text-ink-gray-9">
										{{ __('Tampilkan panel putih di atas desain') }}
									</span>
									<span class="mt-1 block leading-6">
										{{
											__(
												'Matikan jika background/template sudah punya area teks sendiri.'
											)
										}}
									</span>
								</span>
							</label>

							<div
								v-show="design.showContentPanel"
								class="mt-4 rounded-xl bg-surface-gray-1 p-3 ring-1 ring-outline-gray-2"
							>
								<div class="flex items-center justify-between gap-3">
									<label class="text-sm font-semibold text-ink-gray-8">
										{{ __('Opacity panel putih') }}
									</label>
									<span class="text-xs font-semibold text-ink-gray-5">
										{{ Math.round(Number(design.contentPanelOpacity || 0) * 100) }}%
									</span>
								</div>
								<input
									v-model.number="design.contentPanelOpacity"
									class="mt-3 w-full accent-blue-600"
									type="range"
									min="0"
									max="1"
									step="0.05"
								/>
							</div>
						</div>

						<!-- SECTION: TYPOGRAPHY & TEXT CONTENT -->
						<div
							v-show="isSectionVisible('typography')"
							class="rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
						>
							<div class="grid gap-4">
								<div class="grid gap-4 sm:grid-cols-2">
									<div>
										<label
											class="mb-1.5 block text-xs font-semibold text-ink-gray-7"
										>
											{{ __('Format nomor sertifikat') }}
										</label>
										<input
											v-model="design.numberFormat"
											maxlength="120"
											class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 font-mono text-sm text-ink-gray-9"
										/>
										<p class="mt-1.5 text-xs leading-5 text-ink-gray-5">
											Token: {YEAR}, {MONTH}, {DAY}, {EVENT}, {SEQ}, {REG}, {TICKET}
										</p>
									</div>
									<div>
										<label
											class="mb-1.5 block text-xs font-semibold text-ink-gray-7"
										>
											{{ __('Tanggal sertifikat') }}
										</label>
										<select
											v-model="design.issueDateSource"
											class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
											@change="onIssueDateSourceChange"
										>
											<option value="event_end">
												{{ __('Tanggal terbit sertifikat') }}
											</option>
											<option value="today">
												{{ __('Tanggal saat dicetak') }}
											</option>
											<option value="fixed">{{ __('Tanggal khusus') }}</option>
										</select>
									</div>
								</div>

								<div v-show="design.issueDateSource === 'fixed'">
									<label class="mb-1.5 block text-xs font-semibold text-ink-gray-7">
										{{ __('Tanggal khusus') }}
									</label>
									<input
										v-model="design.fixedIssueDate"
										type="date"
										class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
									/>
								</div>

								<div>
									<div class="mb-2 flex items-center justify-between gap-2">
										<label class="text-xs font-semibold text-ink-gray-7">
											{{ __('Nama organisasi') }}
										</label>
										<label
											class="inline-flex cursor-pointer items-center gap-1.5 text-xs font-semibold text-ink-gray-6"
										>
											<input
												v-model="design.textStyles.organizationName.visible"
												type="checkbox"
												class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
											/>
											<span>{{ __('Tampilkan') }}</span>
										</label>
									</div>
									<input
										v-model="design.organizationName"
										maxlength="180"
										placeholder="Contoh: Digital Amore Kriyanesia"
										class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
									/>
								</div>

								<div>
									<div class="mb-2 flex items-center justify-between gap-2">
										<label class="text-xs font-semibold text-ink-gray-7">
											{{ __('Judul sertifikat') }}
										</label>
										<label
											class="inline-flex cursor-pointer items-center gap-1.5 text-xs font-semibold text-ink-gray-6"
										>
											<input
												v-model="design.textStyles.titleText.visible"
												type="checkbox"
												class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
											/>
											<span>{{ __('Tampilkan') }}</span>
										</label>
									</div>
									<input
										v-model="design.titleText"
										maxlength="180"
										class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
									/>
								</div>

								<label
									class="flex cursor-pointer items-center gap-2.5 text-sm font-semibold text-ink-gray-8"
								>
									<input
										v-model="design.showInstitution"
										type="checkbox"
										class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
										@change="syncInstitutionFlag(false)"
									/>
									<span>{{ __('Tampilkan nama instansi peserta') }}</span>
								</label>

								<div>
									<div class="mb-2 flex items-center justify-between gap-2">
										<label class="text-xs font-semibold text-ink-gray-7">
											{{ __('Teks keterangan') }}
										</label>
										<label
											class="inline-flex cursor-pointer items-center gap-1.5 text-xs font-semibold text-ink-gray-6"
										>
											<input
												v-model="design.textStyles.bodyText.visible"
												type="checkbox"
												class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
											/>
											<span>{{ __('Tampilkan') }}</span>
										</label>
									</div>
									<textarea
										v-model="design.bodyText"
										rows="3"
										maxlength="1000"
										class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
									/>
								</div>

								<div>
									<div class="mb-2 flex items-center justify-between gap-2">
										<label class="text-xs font-semibold text-ink-gray-7">
											{{ __('Catatan bawah') }}
										</label>
										<label
											class="inline-flex cursor-pointer items-center gap-1.5 text-xs font-semibold text-ink-gray-6"
										>
											<input
												v-model="design.textStyles.footerText.visible"
												type="checkbox"
												class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
											/>
											<span>{{ __('Tampilkan') }}</span>
										</label>
									</div>
									<input
										v-model="design.footerText"
										maxlength="255"
										class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
									/>
								</div>
							</div>
						</div>

						<!-- SECTION: PER-ELEMENT TYPOGRAPHY STYLES (13 ELEMENTS) -->
						<div
							v-show="isSectionVisible('typography')"
							class="rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
						>
							<div class="flex flex-wrap items-start justify-between gap-3">
								<div>
									<h3 class="text-sm font-semibold text-ink-gray-9">
										{{ __('Tampilan & Gaya Setiap Elemen Teks') }}
									</h3>
									<p class="mt-0.5 text-xs leading-5 text-ink-gray-5">
										{{
											__(
												'Atur show/hide, font, ukuran, warna teks, dan outline pada setiap elemen teks sertifikat.'
											)
										}}
									</p>
								</div>
								<div class="flex flex-wrap items-center gap-1.5">
									<span class="text-[11px] font-semibold text-ink-gray-5">
										Font semua:
									</span>
									<button
										v-for="fontOpt in fontOptions"
										:key="fontOpt.key"
										type="button"
										class="rounded-lg border border-outline-gray-2 bg-surface-gray-1 px-2 py-1 text-[11px] font-semibold text-ink-gray-7 hover:border-blue-300 hover:bg-blue-50 hover:text-blue-700"
										@click="applyFontToAll(fontOpt.key)"
									>
										{{ fontOpt.shortLabel }}
									</button>
									<button
										type="button"
										class="rounded-lg border border-outline-gray-2 px-2 py-1 text-[11px] font-semibold text-ink-gray-5 hover:bg-surface-gray-1"
										@click="resetAllTextStyles"
									>
										Reset
									</button>
								</div>
							</div>

							<div
								class="mt-4 divide-y divide-outline-gray-2 rounded-xl border border-outline-gray-2"
							>
								<div
									v-for="meta in textElementMeta"
									:key="meta.key"
									class="p-3"
								>
									<div class="flex flex-wrap items-center justify-between gap-2">
										<label class="flex cursor-pointer items-center gap-2.5">
											<input
												v-model="design.textStyles[meta.key].visible"
												type="checkbox"
												class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
												@change="
													meta.key === 'institution' &&
														syncInstitutionFlag(true)
												"
											/>
											<span>
												<span class="block text-sm font-semibold text-ink-gray-9">
													{{ meta.label }}
												</span>
												<span class="block text-[11px] text-ink-gray-5">
													{{ meta.hint }}
												</span>
											</span>
										</label>

										<div class="flex items-center gap-2">
											<span
												v-show="design.textStyles[meta.key].visible"
												class="inline-flex items-center gap-1.5 rounded-full bg-surface-gray-2 px-2.5 py-1 text-[11px] font-semibold text-ink-gray-7"
											>
												<span
													class="h-2.5 w-2.5 rounded-full ring-1 ring-slate-300"
													:style="{
														background:
															design.textStyles[meta.key].color ||
															defaultTextColorForKey(meta.key),
													}"
												/>
												<span>
													{{
														fontLabelShort(
															design.textStyles[meta.key].fontFamily
														)
													}}
													&middot; {{ design.textStyles[meta.key].fontSize }}pt
												</span>
												<span
													v-show="
														Number(
															design.textStyles[meta.key].outlineWidth || 0
														) > 0
													"
												>
													&middot; Outline
													{{ design.textStyles[meta.key].outlineWidth }}pt
												</span>
											</span>
											<span
												v-show="!design.textStyles[meta.key].visible"
												class="rounded-full bg-surface-gray-2 px-2.5 py-1 text-[11px] font-semibold text-ink-gray-4"
											>
												Disembunyikan
											</span>
											<button
												type="button"
												class="rounded-lg border border-outline-gray-2 px-2.5 py-1 text-xs font-semibold text-ink-gray-7 transition hover:bg-surface-gray-1"
												:class="
													activeTextStyleKey === meta.key
														? 'border-blue-400 bg-blue-50 text-blue-700'
														: ''
												"
												@click="
													activeTextStyleKey =
														activeTextStyleKey === meta.key ? null : meta.key
												"
											>
												{{ activeTextStyleKey === meta.key ? 'Tutup' : 'Atur' }}
											</button>
										</div>
									</div>

									<div
										v-show="activeTextStyleKey === meta.key"
										class="mt-3 grid gap-3 rounded-xl bg-surface-gray-1 p-3 ring-1 ring-outline-gray-2 sm:grid-cols-2"
									>
										<div>
											<label class="block text-xs font-semibold text-ink-gray-7">
												Font
											</label>
											<select
												v-model="design.textStyles[meta.key].fontFamily"
												class="mt-1 w-full rounded-lg border border-outline-gray-2 bg-surface-base px-2.5 py-1.5 text-xs text-ink-gray-9"
											>
												<option
													v-for="fontOpt in fontOptions"
													:key="fontOpt.key"
													:value="fontOpt.key"
												>
													{{ fontOpt.label }}
												</option>
											</select>
										</div>

										<div>
											<label class="block text-xs font-semibold text-ink-gray-7">
												Gaya huruf
											</label>
											<div class="mt-1 flex gap-1.5">
												<button
													type="button"
													class="flex-1 rounded-lg border px-2 py-1.5 text-xs font-bold transition"
													:class="
														design.textStyles[meta.key].fontWeight === 'bold'
															? 'border-blue-500 bg-blue-50 text-blue-700'
															: 'border-outline-gray-2 bg-surface-base text-ink-gray-7'
													"
													@click="
														design.textStyles[meta.key].fontWeight =
															design.textStyles[meta.key].fontWeight === 'bold'
																? 'normal'
																: 'bold'
													"
												>
													B Bold
												</button>
												<button
													type="button"
													class="flex-1 rounded-lg border px-2 py-1.5 text-xs italic transition"
													:class="
														design.textStyles[meta.key].fontStyle === 'italic'
															? 'border-blue-500 bg-blue-50 text-blue-700'
															: 'border-outline-gray-2 bg-surface-base text-ink-gray-7'
													"
													@click="
														design.textStyles[meta.key].fontStyle =
															design.textStyles[meta.key].fontStyle === 'italic'
																? 'normal'
																: 'italic'
													"
												>
													I Italic
												</button>
												<button
													type="button"
													class="flex-1 rounded-lg border px-2 py-1.5 text-xs underline transition"
													:class="
														design.textStyles[meta.key].underline
															? 'border-blue-500 bg-blue-50 text-blue-700'
															: 'border-outline-gray-2 bg-surface-base text-ink-gray-7'
													"
													@click="
														design.textStyles[meta.key].underline =
															!design.textStyles[meta.key].underline
													"
												>
													U Garis
												</button>
											</div>
										</div>

										<div>
											<div
												class="flex items-center justify-between text-xs font-semibold text-ink-gray-7"
											>
												<span>Ukuran (pt)</span>
												<span>{{ design.textStyles[meta.key].fontSize }} pt</span>
											</div>
											<div class="mt-1 flex items-center gap-2">
												<input
													v-model.number="design.textStyles[meta.key].fontSize"
													class="w-full accent-blue-600"
													type="range"
													min="8"
													max="72"
													step="1"
												/>
												<input
													v-model.number="design.textStyles[meta.key].fontSize"
													class="w-16 rounded-lg border border-outline-gray-2 bg-surface-base px-2 py-1 text-center text-xs"
													type="number"
													min="8"
													max="72"
													step="1"
												/>
											</div>
										</div>

										<div>
											<div
												class="flex items-center justify-between text-xs font-semibold text-ink-gray-7"
											>
												<span>Warna teks</span>
												<button
													v-show="design.textStyles[meta.key].color"
													type="button"
													class="text-[11px] font-semibold text-blue-600 hover:text-blue-700"
													@click="design.textStyles[meta.key].color = null"
												>
													Reset Auto
												</button>
											</div>
											<div class="mt-1 flex items-center gap-2">
												<input
													type="color"
													class="h-9 w-12 cursor-pointer rounded-lg border border-outline-gray-2 bg-white p-0.5"
													:value="
														design.textStyles[meta.key].color ||
														defaultTextColorForKey(meta.key)
													"
													@input="
														design.textStyles[meta.key].color = (
															$event.target as HTMLInputElement
														).value
													"
												/>
												<span class="font-mono text-xs text-ink-gray-6">
													{{
														design.textStyles[meta.key].color ||
														`Auto (${defaultTextColorForKey(meta.key)})`
													}}
												</span>
											</div>
										</div>

										<div
											class="grid gap-3 border-t border-outline-gray-2 pt-3 sm:col-span-2 sm:grid-cols-2"
										>
											<div>
												<div
													class="flex items-center justify-between text-xs font-semibold text-ink-gray-7"
												>
													<span>Ketebalan outline</span>
													<span>
														{{
															Number(
																design.textStyles[meta.key].outlineWidth || 0
															) > 0
																? `${design.textStyles[meta.key].outlineWidth} pt`
																: 'Nonaktif'
														}}
													</span>
												</div>
												<input
													v-model.number="
														design.textStyles[meta.key].outlineWidth
													"
													class="mt-2 w-full accent-blue-600"
													type="range"
													min="0"
													max="6"
													step="0.5"
												/>
											</div>
											<div>
												<label
													class="block text-xs font-semibold text-ink-gray-7"
												>
													Warna outline
												</label>
												<div class="mt-1 flex items-center gap-2">
													<input
														v-model="design.textStyles[meta.key].outlineColor"
														type="color"
														class="h-9 w-12 cursor-pointer rounded-lg border border-outline-gray-2 bg-white p-0.5"
													/>
													<span class="font-mono text-xs text-ink-gray-6">
														{{ design.textStyles[meta.key].outlineColor }}
													</span>
												</div>
											</div>
										</div>

										<div class="border-t border-outline-gray-2 pt-3 sm:col-span-2">
											<div
												class="flex flex-wrap items-center justify-between gap-2 text-xs font-semibold text-ink-gray-7"
											>
												<span>Posisi vertikal teks (Naik / Turun)</span>
												<div class="flex items-center gap-2">
													<span class="font-mono text-[11px]">
														{{
															offsetYLabel(design.textStyles[meta.key].offsetY)
														}}
													</span>
													<button
														v-show="
															Number(
																design.textStyles[meta.key].offsetY || 0
															) !== 0
														"
														type="button"
														class="text-[11px] font-semibold text-blue-600 hover:text-blue-700"
														@click="design.textStyles[meta.key].offsetY = 0"
													>
														Reset 0
													</button>
												</div>
											</div>
											<div class="mt-1.5 flex items-center gap-2">
												<button
													type="button"
													class="rounded-lg border border-outline-gray-2 bg-surface-base px-2.5 py-1 text-xs font-semibold text-ink-gray-7 hover:bg-surface-gray-2"
													@click="
														design.textStyles[meta.key].offsetY = Math.max(
															-120,
															Number(
																design.textStyles[meta.key].offsetY || 0
															) - 2
														)
													"
												>
													&uarr; Naik
												</button>
												<input
													v-model.number="design.textStyles[meta.key].offsetY"
													class="w-full accent-blue-600"
													type="range"
													min="-120"
													max="120"
													step="1"
												/>
												<button
													type="button"
													class="rounded-lg border border-outline-gray-2 bg-surface-base px-2.5 py-1 text-xs font-semibold text-ink-gray-7 hover:bg-surface-gray-2"
													@click="
														design.textStyles[meta.key].offsetY = Math.min(
															120,
															Number(
																design.textStyles[meta.key].offsetY || 0
															) + 2
														)
													"
												>
													&darr; Turun
												</button>
												<input
													v-model.number="design.textStyles[meta.key].offsetY"
													class="w-16 rounded-lg border border-outline-gray-2 bg-surface-base px-2 py-1 text-center text-xs"
													type="number"
													min="-120"
													max="120"
													step="1"
												/>
											</div>
										</div>
									</div>
								</div>
							</div>
						</div>

						<!-- SECTION: SIGNATURES (MULTI TTD) -->
						<div
							v-show="isSectionVisible('signatures')"
							:class="
								previewLayout !== 'side' && editorSection === 'signatures'
									? 'lg:col-span-2'
									: ''
							"
							class="rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
						>
							<div class="flex items-center justify-between gap-3">
								<div>
									<h3 class="text-sm font-semibold text-ink-gray-9">
										{{ __('Tanda Tangan (Multi TTD)') }}
									</h3>
									<p class="mt-0.5 text-xs leading-5 text-ink-gray-5">
										{{
											__(
												'Tambahkan 1 sampai maksimal 3 penanda tangan beserta gambar tanda tangan masing-masing.'
											)
										}}
									</p>
								</div>
								<Button
									size="sm"
									:disabled="design.signatures.length >= 3"
									@click="addSignature"
								>
									+ {{ __('Tambah TTD') }}
								</Button>
							</div>

							<div
								v-show="design.signatures.length === 2"
								class="mt-4 rounded-xl border border-outline-gray-2 bg-surface-gray-1 p-3.5"
							>
								<p class="text-xs font-semibold text-ink-gray-9">
									{{ __('Posisi 2 Tanda Tangan') }}
								</p>
								<p class="mt-0.5 text-[11px] text-ink-gray-5">
									{{
										__(
											'Pilih penempatan dua tanda tangan pada bagian bawah sertifikat.'
										)
									}}
								</p>
								<div class="mt-2.5 grid gap-2 sm:grid-cols-3">
									<label
										v-for="opt in signatureLayoutOptions"
										:key="opt.value"
										class="relative cursor-pointer overflow-hidden rounded-lg border p-2.5 text-xs transition"
										:class="
											design.signatureLayout === opt.value
												? 'border-blue-500 bg-blue-50 text-blue-900 ring-1 ring-blue-500'
												: 'border-outline-gray-2 bg-surface-base text-ink-gray-7 hover:border-blue-300'
										"
									>
										<input
											v-model="design.signatureLayout"
											type="radio"
											class="sr-only left-0 top-0"
											:value="opt.value"
										/>
										<span class="block font-semibold">{{ opt.title }}</span>
										<span class="mt-0.5 block text-[11px] opacity-75">
											{{ opt.desc }}
										</span>
									</label>
								</div>
							</div>

							<div class="mt-4 space-y-4">
								<div
									v-if="design.signatures.length === 0"
									class="rounded-xl border border-dashed border-outline-gray-3 bg-surface-gray-1 p-4 text-center text-xs text-ink-gray-5"
								>
									{{
										__(
											'Belum ada penanda tangan. Klik "Tambah TTD" jika ingin menampilkan blok tanda tangan.'
										)
									}}
								</div>

								<div
									v-for="(sig, index) in design.signatures"
									:key="sig.id"
									class="rounded-xl border border-outline-gray-2 bg-surface-gray-1 p-4"
								>
									<div
										class="flex items-center justify-between gap-2 border-b border-outline-gray-2 pb-2.5"
									>
										<span
											class="text-xs font-bold uppercase tracking-wider text-ink-gray-6"
										>
											Penanda Tangan #{{ index + 1 }}
										</span>
										<button
											type="button"
											class="text-xs font-semibold text-red-600 hover:text-red-700"
											@click="removeSignature(index)"
										>
											{{ __('Hapus TTD') }}
										</button>
									</div>

									<div class="mt-3 grid gap-3 sm:grid-cols-2">
										<div>
											<label class="mb-1 block text-xs font-semibold text-ink-gray-7">
												{{ __('Nama penanda tangan') }}
											</label>
											<input
												v-model="sig.signerName"
												maxlength="150"
												placeholder="Contoh: Dr. Budi Santoso"
												class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
											/>
										</div>
										<div>
											<label class="mb-1 block text-xs font-semibold text-ink-gray-7">
												{{ __('Jabatan penanda tangan') }}
											</label>
											<input
												v-model="sig.signerTitle"
												maxlength="150"
												placeholder="Contoh: Direktur Utama"
												class="w-full rounded-lg border border-outline-gray-2 bg-surface-base px-3 py-2 text-sm text-ink-gray-9"
											/>
										</div>
									</div>

									<div class="mt-3">
										<div class="mb-1.5 flex items-center justify-between gap-2">
											<label class="text-xs font-semibold text-ink-gray-7">
												{{ __('Gambar tanda tangan (opsional)') }}
											</label>
											<button
												v-if="sig.signatureUrl"
												type="button"
												class="text-xs font-semibold text-red-600 hover:text-red-700"
												@click="sig.signatureUrl = ''"
											>
												{{ __('Hapus gambar') }}
											</button>
										</div>
										<FileUploader
											:fileTypes="imageTypes"
											:private="false"
											:validateFile="validateImage"
											@success="(file) => (sig.signatureUrl = file.file_url)"
										>
											<template #default="{ openFileSelector, uploading }">
												<Button :loading="uploading" @click="openFileSelector">
													{{
														sig.signatureUrl
															? __('Ganti Gambar TTD')
															: __('Upload Gambar TTD')
													}}
												</Button>
											</template>
										</FileUploader>
										<p class="mt-1 text-[11px] text-ink-gray-5">
											{{
												__(
													'PNG/WebP transparan memberi hasil paling bersih.'
												)
											}}
										</p>
										<div
											v-if="sig.signatureUrl"
											class="mt-2.5 flex flex-wrap items-center gap-4 rounded-xl bg-surface-base p-3 ring-1 ring-outline-gray-2"
										>
											<img
												:src="sig.signatureUrl"
												alt=""
												class="h-12 max-w-32 object-contain"
											/>
											<label
												class="flex-1 text-xs font-semibold text-ink-gray-7"
											>
												Zoom tanda tangan ({{
													Number(sig.signatureScale || 1).toFixed(2)
												}}x)
												<input
													v-model.number="sig.signatureScale"
													class="mt-1.5 w-full accent-blue-600"
													type="range"
													min="0.5"
													max="2"
													step="0.05"
												/>
											</label>
										</div>
									</div>
								</div>
							</div>
						</div>

						<!-- SECTION: MULTI-LOGO & QR CODE -->
						<div
							v-show="isSectionVisible('media')"
							:class="
								previewLayout !== 'side' && editorSection === 'media'
									? 'lg:col-span-2'
									: ''
							"
							class="space-y-5 rounded-2xl border border-outline-gray-2 bg-surface-base p-5"
						>
							<div>
								<div class="flex items-center justify-between gap-3">
									<div>
										<h3 class="text-sm font-semibold text-ink-gray-9">
											{{ __('Logo Sertifikat (Multi Logo)') }}
										</h3>
										<p class="mt-0.5 text-xs leading-5 text-ink-gray-5">
											{{
												__(
													'Tambahkan beberapa logo (penyelenggara, sponsor, partner). Seret langsung tiap logo di preview untuk atur posisi.'
												)
											}}
										</p>
									</div>
									<Button
										size="sm"
										:disabled="design.logos.length >= 12"
										@click="addLogo"
									>
										+ {{ __('Tambah Logo') }}
									</Button>
								</div>

								<div class="mt-4 space-y-3">
									<div
										v-if="design.logos.length === 0"
										class="rounded-xl border border-dashed border-outline-gray-3 bg-surface-gray-1 p-4 text-center text-xs text-ink-gray-5"
									>
										{{
											__(
												'Belum ada logo. Klik "Tambah Logo" untuk mengunggah logo sertifikat.'
											)
										}}
									</div>

									<div
										v-for="(logo, index) in design.logos"
										:key="logo.id"
										class="rounded-xl border border-outline-gray-2 bg-surface-gray-1 p-3.5"
									>
										<div class="flex items-center justify-between gap-2 pb-2">
											<span
												class="text-xs font-bold uppercase tracking-wider text-ink-gray-6"
											>
												Logo #{{ index + 1 }}
											</span>
											<button
												type="button"
												class="text-xs font-semibold text-red-600 hover:text-red-700"
												@click="design.logos.splice(index, 1)"
											>
												{{ __('Hapus') }}
											</button>
										</div>

										<div class="flex flex-wrap items-center gap-3">
											<img
												v-if="logo.url"
												:src="logo.url"
												alt=""
												class="h-11 w-16 rounded-lg bg-white object-contain p-1 ring-1 ring-outline-gray-2"
											/>
											<div class="min-w-0 flex-1">
												<FileUploader
													:fileTypes="imageTypes"
													:private="false"
													:validateFile="validateImage"
													@success="(file) => (logo.url = file.file_url)"
												>
													<template #default="{ openFileSelector, uploading }">
														<Button
															size="sm"
															:loading="uploading"
															@click="openFileSelector"
														>
															{{
																logo.url
																	? __('Ganti Logo')
																	: __('Upload Logo')
															}}
														</Button>
													</template>
												</FileUploader>
											</div>
										</div>

										<div
											class="mt-3 grid gap-3 rounded-xl bg-surface-base p-3 ring-1 ring-outline-gray-2 sm:grid-cols-3"
										>
											<label class="text-xs font-semibold text-ink-gray-7">
												Posisi X ({{ logo.offsetX }}%)
												<input
													v-model.number="logo.offsetX"
													class="mt-1.5 w-full accent-blue-600"
													type="range"
													min="0"
													max="100"
													step="1"
												/>
											</label>
											<label class="text-xs font-semibold text-ink-gray-7">
												Posisi Y ({{ logo.offsetY }}%)
												<input
													v-model.number="logo.offsetY"
													class="mt-1.5 w-full accent-blue-600"
													type="range"
													min="0"
													max="100"
													step="1"
												/>
											</label>
											<label class="text-xs font-semibold text-ink-gray-7">
												Zoom ({{ Number(logo.scale || 1).toFixed(2) }}x)
												<input
													v-model.number="logo.scale"
													class="mt-1.5 w-full accent-blue-600"
													type="range"
													min="0.3"
													max="2.5"
													step="0.05"
												/>
											</label>
										</div>
									</div>
								</div>
							</div>

							<!-- QR Code Verification -->
							<div class="border-t border-outline-gray-2 pt-4">
								<label
									class="flex cursor-pointer items-center gap-2.5 text-sm font-semibold text-ink-gray-8"
								>
									<input
										v-model="design.showQrCode"
										type="checkbox"
										class="rounded border-slate-300 text-blue-600 focus:ring-blue-500"
									/>
									<span>{{ __('Tampilkan QR Code Verifikasi') }}</span>
								</label>
								<p class="mt-1.5 text-xs leading-5 text-ink-gray-5">
									{{
										__(
											'QR code untuk cek keaslian sertifikat di halaman verifikasi publik (/verify). Seret QR code di preview untuk atur posisi bebas.'
										)
									}}
								</p>
								<div
									v-if="design.showQrCode"
									class="mt-3 grid gap-3 rounded-xl bg-surface-gray-1 p-3 ring-1 ring-outline-gray-2 sm:grid-cols-3"
								>
									<label class="text-xs font-semibold text-ink-gray-7">
										Posisi X ({{ design.qrOffsetX }}%)
										<input
											v-model.number="design.qrOffsetX"
											class="mt-2 w-full accent-blue-600"
											type="range"
											min="0"
											max="100"
											step="1"
										/>
									</label>
									<label class="text-xs font-semibold text-ink-gray-7">
										Posisi Y ({{ design.qrOffsetY }}%)
										<input
											v-model.number="design.qrOffsetY"
											class="mt-2 w-full accent-blue-600"
											type="range"
											min="0"
											max="100"
											step="1"
										/>
									</label>
									<label class="text-xs font-semibold text-ink-gray-7">
										Zoom ({{ Number(design.qrScale || 1).toFixed(2) }}x)
										<input
											v-model.number="design.qrScale"
											class="mt-2 w-full accent-blue-600"
											type="range"
											min="0.5"
											max="2"
											step="0.05"
										/>
									</label>
								</div>
							</div>
						</div>
					</div>
				</div>
			</div>
		</template>
	</section>
</template>

<script setup lang="ts">
import {
	computed,
	onBeforeUnmount,
	onMounted,
	reactive,
	ref,
	watch,
	nextTick,
} from 'vue'
import type { CSSProperties } from 'vue'
import { Button, FileUploader } from 'frappe-ui'
import { validateFile } from '@/utils'
import {
	CERTIFICATE_FONT_OPTIONS,
	CERTIFICATE_PALETTES,
	CERTIFICATE_PAPER_SIZES,
	CERTIFICATE_TEMPLATES,
	CERTIFICATE_TEXT_ELEMENT_META,
	createDefaultCertificateDesign,
	mergeCertificateTextStyles,
	parseCertificateDesignJson,
	previewCertificateNumber,
	serializeCertificateDesign,
	type CertificateFontFamily,
	type CertificateLogoItem,
	type CertificateSignatureItem,
	type CertificateTextElementKey,
} from '@/utils/certificateDesign'

const props = withDefaults(
	defineProps<{
		modelValue?: string
		courseTitle?: string
		issueDate?: string
		certificateNumber?: string
		memberName?: string
		institutionName?: string
		alwaysOpen?: boolean
		showEnableToggle?: boolean
		defaultDesignJson?: string
	}>(),
	{
		modelValue: '',
		courseTitle: '',
		issueDate: '',
		certificateNumber: '',
		memberName: '',
		institutionName: '',
		alwaysOpen: false,
		showEnableToggle: false,
		defaultDesignJson: '',
	}
)

const emit = defineEmits<{
	(e: 'update:modelValue', value: string): void
}>()

const templates = CERTIFICATE_TEMPLATES
const palettes = CERTIFICATE_PALETTES
const paperSizes = CERTIFICATE_PAPER_SIZES
const fontOptions = CERTIFICATE_FONT_OPTIONS
const textElementMeta = CERTIFICATE_TEXT_ELEMENT_META
const imageTypes = ['.png', '.jpg', '.jpeg', '.webp']
const validateImage = (file: File) => validateFile(file, true, 'image')

const editorSections = [
	{ key: 'general', label: 'Umum & Desain' },
	{ key: 'typography', label: 'Teks & Gaya' },
	{ key: 'signatures', label: 'Tanda Tangan' },
	{ key: 'media', label: 'Logo & QR Code' },
	{ key: 'all', label: 'Semua Pengaturan' },
] as const

const signatureLayoutOptions = [
	{
		value: 'default',
		title: 'Standar (Tengah & Kanan)',
		desc: 'Tanggal di kiri, 2 TTD di tengah–kanan',
	},
	{
		value: 'left_center',
		title: 'Kiri & Tengah',
		desc: 'TTD #1 di kiri, TTD #2 di tengah',
	},
	{
		value: 'left_right',
		title: 'Kiri & Kanan',
		desc: 'TTD #1 di kiri, TTD #2 di kanan',
	},
] as const

const design = reactive(createDefaultCertificateDesign())
const isActive = computed(() => props.alwaysOpen || Boolean(props.modelValue))
const activeTextStyleKey = ref<CertificateTextElementKey | null>('recipientName')
const previewLayout = ref<'top' | 'side'>('top')
const editorSection = ref<'general' | 'typography' | 'signatures' | 'media' | 'all'>(
	'general'
)

const previewViewportEl = ref<HTMLElement | null>(null)
const previewScale = ref(1)
let resizeObserver: ResizeObserver | null = null

let syncing = false
watch(
	() => props.modelValue,
	(raw) => {
		if (raw && raw === serializeCertificateDesign(design)) return
		syncing = true
		const parsed = parseCertificateDesignJson(raw)
		Object.assign(design, parsed)
		syncing = false
		void nextTick(() => updatePreviewScale())
	},
	{ immediate: true }
)

watch(
	design,
	() => {
		if (syncing) return
		if (props.alwaysOpen || props.modelValue) {
			emit('update:modelValue', serializeCertificateDesign(design))
		}
	},
	{ deep: true }
)

function enableEditor() {
	emit('update:modelValue', serializeCertificateDesign(design))
	void nextTick(() => updatePreviewScale())
}

function disableEditor() {
	emit('update:modelValue', '')
}

function loadDefaultDesign() {
	if (!props.defaultDesignJson) return
	syncing = true
	Object.assign(design, parseCertificateDesignJson(props.defaultDesignJson))
	syncing = false
	emit('update:modelValue', serializeCertificateDesign(design))
	void nextTick(() => updatePreviewScale())
}

function updatePreviewScale() {
	const el = previewViewportEl.value
	if (!el) return
	const avail = el.clientWidth
	if (!avail || avail <= 0) return
	previewScale.value = Math.min(1, avail / currentPaper.value.widthPt)
}

function setPreviewLayout(mode: 'top' | 'side') {
	previewLayout.value = mode
	try {
		window.localStorage?.setItem('lumina_cert_preview_layout', mode)
	} catch {
		// ignore storage errors
	}
	void nextTick(() => updatePreviewScale())
}

function isSectionVisible(
	key: 'general' | 'typography' | 'signatures' | 'media'
): boolean {
	if (previewLayout.value === 'side') return true
	return editorSection.value === 'all' || editorSection.value === key
}

onMounted(() => {
	try {
		const saved = window.localStorage?.getItem('lumina_cert_preview_layout')
		if (saved === 'top' || saved === 'side') previewLayout.value = saved
	} catch {
		// ignore
	}
	updatePreviewScale()
	if (typeof ResizeObserver !== 'undefined' && previewViewportEl.value) {
		resizeObserver = new ResizeObserver(() => updatePreviewScale())
		resizeObserver.observe(previewViewportEl.value)
	}
})

watch(
	() => previewViewportEl.value,
	(el) => {
		if (!el) return
		updatePreviewScale()
		if (typeof ResizeObserver !== 'undefined') {
			resizeObserver?.disconnect()
			resizeObserver = new ResizeObserver(() => updatePreviewScale())
			resizeObserver.observe(el)
		}
	}
)

watch(
	() => design.paperSize,
	() => void nextTick(() => updatePreviewScale())
)

onBeforeUnmount(() => {
	resizeObserver?.disconnect()
})

const currentPalette = computed(
	() =>
		palettes.find((p) => p.key === design.templateColor) || palettes[0]
)

const currentPaper = computed(
	() =>
		paperSizes.find((p) => p.key === design.paperSize) || paperSizes[0]
)

function ptCqi(ptValue: number): string {
	const safeW = currentPaper.value.widthPt > 0 ? currentPaper.value.widthPt : 842
	return `${((Number(ptValue || 0) / safeW) * 100).toFixed(4)}cqi`
}

const previewFrameStyle = computed<CSSProperties>(() => {
	const s = Number(previewScale.value || 1)
	return {
		width: `${(currentPaper.value.widthPt * s).toFixed(2)}px`,
		height: `${(currentPaper.value.heightPt * s).toFixed(2)}px`,
	}
})

const previewSheetCombinedStyle = computed<CSSProperties>(() => {
	const s = Number(previewScale.value || 1)
	const pal = currentPalette.value
	let background = `linear-gradient(135deg, ${pal.soft}, #fff 48%, ${pal.wash})`
	if (design.designType === 'background' && design.backgroundPath) {
		background = '#f1f5f9'
	} else if (design.templateKey === 'split') {
		background = `linear-gradient(90deg, ${pal.accent} 0 31%, ${pal.soft} 31% 100%)`
	} else if (design.templateKey === 'editorial') {
		background = `linear-gradient(180deg, #fff 0 62%, ${pal.soft} 62% 100%)`
	}
	return {
		width: `${currentPaper.value.widthPt}px`,
		height: `${currentPaper.value.heightPt}px`,
		containerType: 'inline-size',
		transform: `scale(${s})`,
		transformOrigin: 'top left',
		background,
	} as CSSProperties
})

function miniStyle(tplKey: string): CSSProperties {
	const pal = currentPalette.value
	if (tplKey === 'split') {
		return {
			background: `linear-gradient(90deg, ${pal.accent} 0 34%, ${pal.soft} 34% 100%)`,
		}
	}
	if (tplKey === 'bold') {
		return {
			background: `linear-gradient(135deg, ${pal.soft}, #fff 45%, ${pal.wash})`,
		}
	}
	if (tplKey === 'editorial') {
		return {
			background: `linear-gradient(180deg, #fff 0 58%, ${pal.soft} 58% 100%)`,
		}
	}
	return {
		background: `linear-gradient(135deg, ${pal.soft}, #fff 48%, ${pal.wash})`,
	}
}

const backgroundTransformStyle = computed<CSSProperties>(() => ({
	transform: `translate(${design.backgroundOffsetX || 0}%, ${design.backgroundOffsetY || 0}%) scale(${design.backgroundScale || 1})`,
	transformOrigin: 'center',
}))

const contentLayoutClass = computed(() => {
	if (design.designType !== 'template')
		return 'items-center justify-between text-center'
	if (design.templateKey === 'editorial')
		return 'items-start justify-between text-left'
	if (design.templateKey === 'split')
		return 'items-stretch justify-between text-left'
	return 'items-center justify-between text-center'
})

const contentPanelStyle = computed<CSSProperties>(() => {
	const out: CSSProperties = {
		padding: '4.4cqi',
		borderRadius: '1.5cqi',
	}
	if (design.showContentPanel) {
		const op = Math.min(1, Math.max(0, Number(design.contentPanelOpacity ?? 0.75)))
		out.background = `rgba(255,255,255,${op})`
	}
	return out
})

const withoutPanelDark = computed(
	() => !design.showContentPanel && design.templateColor === 'navy'
)

function defaultTextColorForKey(key: CertificateTextElementKey): string {
	const dark = withoutPanelDark.value
	if (key === 'organizationName') {
		return design.showContentPanel
			? currentPalette.value.accent
			: dark
				? '#cbd5e1'
				: '#64748b'
	}
	if (
		[
			'titleText',
			'recipientName',
			'eventName',
			'issueDate',
			'signerName',
		].includes(key)
	) {
		return dark ? '#ffffff' : '#020617'
	}
	if (key === 'institution') return dark ? '#e2e8f0' : '#1e293b'
	if (['bodyText', 'dateLabel'].includes(key))
		return dark ? '#e2e8f0' : '#475569'
	return dark ? '#cbd5e1' : '#64748b'
}

function textStyleCss(key: CertificateTextElementKey): CSSProperties {
	const style = design.textStyles[key]
	const w = currentPaper.value.widthPt || 842
	const fontOpt =
		fontOptions.find((f) => f.key === style.fontFamily) || fontOptions[0]
	const color = style.color || defaultTextColorForKey(key)
	const sizeCqi = `${((Number(style.fontSize || 14) / w) * 100).toFixed(4)}cqi`
	const lineHeightMap: Partial<Record<CertificateTextElementKey, string>> = {
		titleText: '1.12',
		bodyText: '1.22',
		eventName: '1.15',
		footerText: '1.28',
		signerName: '1.28',
		signerTitle: '1.28',
	}
	const css: CSSProperties = {
		fontFamily: fontOpt.cssFamily,
		fontWeight: style.fontWeight === 'bold' ? '700' : '400',
		fontStyle: style.fontStyle === 'italic' ? 'italic' : 'normal',
		fontSize: sizeCqi,
		color,
		lineHeight: lineHeightMap[key] || '1',
	}
	if (key === 'organizationName') css.letterSpacing = '0.18em'
	if (style.underline) {
		css.textDecoration = 'underline'
		css.textUnderlineOffset = '0.15em'
	}
	const offsetY = Number(style.offsetY || 0)
	if (offsetY !== 0) {
		css.position = 'relative'
		css.top = `${((offsetY / w) * 100).toFixed(4)}cqi`
	}
	const outlineW = Number(style.outlineWidth || 0)
	if (outlineW > 0) {
		const strokeCqi = `${(((outlineW * 2) / w) * 100).toFixed(4)}cqi`
		;(css as Record<string, string>).webkitTextStroke = `${strokeCqi} ${style.outlineColor || '#ffffff'}`
		;(css as Record<string, string>).paintOrder = 'stroke fill'
	}
	return css
}

function isTextVisible(key: CertificateTextElementKey): boolean {
	return Boolean(design.textStyles[key]?.visible)
}

function syncInstitutionFlag(fromTextStyles: boolean) {
	if (fromTextStyles) {
		design.showInstitution = Boolean(design.textStyles.institution.visible)
	} else {
		design.textStyles.institution.visible = Boolean(design.showInstitution)
	}
}

function applyFontToAll(family: CertificateFontFamily) {
	for (const meta of textElementMeta) {
		design.textStyles[meta.key].fontFamily = family
	}
}

function resetAllTextStyles() {
	design.textStyles = mergeCertificateTextStyles({}, design.showInstitution)
}

function fontLabelShort(family: CertificateFontFamily): string {
	return (
		fontOptions.find((f) => f.key === family)?.shortLabel || 'Sans'
	)
}

function offsetYLabel(val: number): string {
	const n = Number(val || 0)
	if (n === 0) return 'Normal (0 pt)'
	return n < 0 ? `Naik ${Math.abs(n)} pt` : `Turun ${n} pt`
}

function onIssueDateSourceChange() {
	if (design.issueDateSource === 'fixed' && !design.fixedIssueDate) {
		const d = new Date()
		design.fixedIssueDate = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
	}
}

const hasLeftFooter = computed(
	() =>
		isTextVisible('dateLabel') ||
		isTextVisible('issueDate') ||
		isTextVisible('footerText')
)

const footerContainerClass = computed(() => {
	const count = design.signatures.length
	const layout = design.signatureLayout || 'default'
	if (count === 2 && (layout === 'left_center' || layout === 'left_right')) {
		return 'grid-cols-3 items-end'
	}
	if (count >= 3) return 'grid-cols-1'
	if (count === 2) {
		return hasLeftFooter.value
			? 'grid-cols-[minmax(0,0.75fr)_minmax(0,1.25fr)]'
			: 'grid-cols-1'
	}
	if (count === 1) return 'grid-cols-2'
	return 'grid-cols-1'
})

function signatureImageStyle(sig: CertificateSignatureItem): CSSProperties {
	const scale = Number(sig.signatureScale || 1)
	return {
		maxHeight: ptCqi(52 * scale),
		maxWidth: `min(100%, ${ptCqi(150 * scale)})`,
		width: 'auto',
		height: 'auto',
		marginBottom: ptCqi(8),
	}
}

function addSignature() {
	if (design.signatures.length >= 3) return
	design.signatures.push({
		id: `sig-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
		signerName: '',
		signerTitle: '',
		signatureUrl: '',
		signatureScale: 1,
	})
}

function removeSignature(index: number) {
	design.signatures.splice(index, 1)
}

function addLogo() {
	if (design.logos.length >= 12) return
	const offsetStep = (design.logos.length % 4) * 14
	design.logos.push({
		id: `logo-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
		url: '',
		position: 'free',
		scale: 1,
		offsetX: Math.max(12, 86 - offsetStep),
		offsetY: 12,
	})
}

function logoTransformStyle(logo: CertificateLogoItem): CSSProperties {
	const scale = Number(logo.scale || 1)
	const x = Math.min(100, Math.max(0, Number(logo.offsetX ?? 86)))
	const y = Math.min(100, Math.max(0, Number(logo.offsetY ?? 12)))
	return {
		left: `${x}%`,
		top: `${y}%`,
		maxWidth: ptCqi(96),
		maxHeight: ptCqi(48),
		width: 'auto',
		height: 'auto',
		transform: `translate(-50%, -50%) scale(${scale})`,
		transformOrigin: 'center',
	}
}

const qrTransformStyle = computed<CSSProperties>(() => {
	const scale = Number(design.qrScale || 1)
	const x = Math.min(100, Math.max(0, Number(design.qrOffsetX ?? 86)))
	const y = Math.min(100, Math.max(0, Number(design.qrOffsetY ?? 84)))
	return {
		left: `${x}%`,
		top: `${y}%`,
		width: ptCqi(56),
		height: ptCqi(56),
		transform: `translate(-50%, -50%) scale(${scale})`,
		transformOrigin: 'center',
	}
})

const previewNumberText = computed(() => {
	if (props.certificateNumber) return props.certificateNumber
	return previewCertificateNumber(design.numberFormat, props.courseTitle || '')
})

const previewIssueDateText = computed(() => {
	let source = new Date()
	if (design.issueDateSource === 'fixed' && design.fixedIssueDate) {
		source = new Date(`${design.fixedIssueDate}T00:00:00`)
	} else if (design.issueDateSource === 'event_end' && props.issueDate) {
		source = new Date(props.issueDate)
	}
	if (Number.isNaN(source.getTime())) source = new Date()
	return source.toLocaleDateString('id-ID', {
		day: '2-digit',
		month: 'long',
		year: 'numeric',
	})
})

function startBackgroundDrag(event: PointerEvent) {
	if (design.designType !== 'background' || !design.backgroundPath) return
	const target = event.target as HTMLElement | null
	if (
		target?.closest('[data-certificate-logo]') ||
		target?.closest('[data-certificate-qr]')
	)
		return
	event.preventDefault()

	const preview = event.currentTarget as HTMLElement
	const pointerId = event.pointerId
	const startX = event.clientX
	const startY = event.clientY
	const startOX = Number(design.backgroundOffsetX || 0)
	const startOY = Number(design.backgroundOffsetY || 0)

	const move = (ev: PointerEvent) => {
		if (ev.pointerId !== pointerId) return
		const rect = preview.getBoundingClientRect()
		if (!rect.width || !rect.height) return
		const dx = ((ev.clientX - startX) / rect.width) * 100
		const dy = ((ev.clientY - startY) / rect.height) * 100
		design.backgroundOffsetX = Math.min(50, Math.max(-50, Math.round(startOX + dx)))
		design.backgroundOffsetY = Math.min(50, Math.max(-50, Math.round(startOY + dy)))
	}
	const stop = () => {
		window.removeEventListener('pointermove', move)
		window.removeEventListener('pointerup', stop)
		window.removeEventListener('pointercancel', stop)
	}
	window.addEventListener('pointermove', move)
	window.addEventListener('pointerup', stop)
	window.addEventListener('pointercancel', stop)
}

function startLogoDrag(event: PointerEvent, index: number) {
	const logo = design.logos[index]
	if (!logo || !logo.url) return
	event.preventDefault()

	const target = event.currentTarget as HTMLElement
	const preview = target.closest('[data-certificate-preview]') as HTMLElement | null
	if (!preview) return
	const pointerId = event.pointerId
	const targetRect = target.getBoundingClientRect()
	const startPX = event.clientX
	const startPY = event.clientY
	const startCX = targetRect.left + targetRect.width / 2
	const startCY = targetRect.top + targetRect.height / 2

	logo.position = 'free'
	const move = (ev: PointerEvent) => {
		if (ev.pointerId !== pointerId) return
		const rect = preview.getBoundingClientRect()
		if (!rect.width || !rect.height) return
		const cx = startCX + ev.clientX - startPX
		const cy = startCY + ev.clientY - startPY
		logo.offsetX = Math.min(
			100,
			Math.max(0, Math.round(((cx - rect.left) / rect.width) * 100))
		)
		logo.offsetY = Math.min(
			100,
			Math.max(0, Math.round(((cy - rect.top) / rect.height) * 100))
		)
	}
	const stop = () => {
		window.removeEventListener('pointermove', move)
		window.removeEventListener('pointerup', stop)
		window.removeEventListener('pointercancel', stop)
	}
	window.addEventListener('pointermove', move)
	window.addEventListener('pointerup', stop)
	window.addEventListener('pointercancel', stop)
}

function startQrDrag(event: PointerEvent) {
	event.preventDefault()
	const target = event.currentTarget as HTMLElement
	const preview = target.closest('[data-certificate-preview]') as HTMLElement | null
	if (!preview) return
	const pointerId = event.pointerId
	const targetRect = target.getBoundingClientRect()
	const startPX = event.clientX
	const startPY = event.clientY
	const startCX = targetRect.left + targetRect.width / 2
	const startCY = targetRect.top + targetRect.height / 2

	design.qrPosition = 'free'
	const move = (ev: PointerEvent) => {
		if (ev.pointerId !== pointerId) return
		const rect = preview.getBoundingClientRect()
		if (!rect.width || !rect.height) return
		const cx = startCX + ev.clientX - startPX
		const cy = startCY + ev.clientY - startPY
		design.qrOffsetX = Math.min(
			100,
			Math.max(0, Math.round(((cx - rect.left) / rect.width) * 100))
		)
		design.qrOffsetY = Math.min(
			100,
			Math.max(0, Math.round(((cy - rect.top) / rect.height) * 100))
		)
	}
	const stop = () => {
		window.removeEventListener('pointermove', move)
		window.removeEventListener('pointerup', stop)
		window.removeEventListener('pointercancel', stop)
	}
	window.addEventListener('pointermove', move)
	window.addEventListener('pointerup', stop)
	window.addEventListener('pointercancel', stop)
}
</script>
